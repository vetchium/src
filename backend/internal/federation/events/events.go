// Package events carries effects of committed authoritative changes to the
// home tenant of a destination principal through a transactional outbox and
// inbox (agent-guides/federation.md, Transactional outbox and inbox).
//
// A write transaction calls Enqueue beside its state change. A feature
// registers the receiving Kind and its Handler in eventkinds.Registry. The
// workers' Deliverer, the routing, the transport, the inbox receipt, and
// the per-aggregate watermark are all here, so no feature carries its own
// delivery protocol.
package events

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/meshwire"
)

// Principal is the Hub user or Org whose home tenant receives the event.
type Principal struct {
	Type directoryspec.PrincipalType
	DID  pgtype.UUID
}

func (p Principal) valid() bool {
	return directoryspec.IsPrincipal(
		p.Type, directoryspec.PrincipalDID(dbvalue.FormatUUID(p.DID)),
	)
}

// shardDestinationType is the outbox's destination type of an event addressed
// to a country_shard.
const shardDestinationType = "country_shard"

// validDestination reports whether exactly one of a principal and a number
// names the destination.
func validDestination(principal Principal, number int32) bool {
	if number != 0 {
		return principal == (Principal{}) && number > 0
	}
	return principal.valid()
}

func destinationType(principal Principal, number int32) string {
	if number != 0 {
		return shardDestinationType
	}
	return string(principal.Type)
}

// Event is what a receiver's Handler applies. Every delivery of one event
// carries identical values.
type Event struct {
	EventID pgtype.UUID
	// SourceTenantID is the enqueuing tenant, from its mesh certificate or,
	// in process, this tenant.
	SourceTenantID string
	// TenantID is the receiving tenant.
	TenantID string
	Kind     federationspec.EventKind
	// SourceCountryShardID is the number of the account whose change the event
	// reports, checked before a Handler runs.
	SourceCountryShardID int32
	// Destination is the principal the event is for. It is the zero value
	// for an event to every account of DestinationCountryShardID that it
	// concerns.
	Destination               Principal
	DestinationCountryShardID int32
	AggregateType             federationspec.AggregateType
	AggregateID               string
	AggregateVersion          int64
	Payload                   json.RawMessage
}

// Handler applies one event kind at the destination tenant, writing through
// sqlc.New(tx). It runs only for an event newer than every version of its
// aggregate already applied for that kind and destination; its writes
// commit with the inbox receipt, whose audit event covers them, and a
// returned error rolls everything back for a later redelivery.
type Handler func(context.Context, pgx.Tx, Event) error

// Origin names the principal an event reports on at its source, such as the
// Org whose application changed. ok is false when the event names none; the
// receiver then refuses it as an error, redelivered until fixed.
type Origin func(Event) (Principal, bool)

// DecodePayload decodes the payload of event into target and refuses unknown
// fields. A Handler and its Origin both read a payload through it.
func DecodePayload(event Event, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(event.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil ||
		decoder.Decode(&struct{}{}) != io.EOF {
		return fmt.Errorf("decode %s payload: %v", event.Kind, err)
	}
	return nil
}

// PayloadOrigin is the Origin that did reads from the payload of type P, which
// is the type that the kind's Handler decodes. Both therefore see one value:
// JSON keys match fields without regard to case, so a second reading of the
// payload by other rules could name another account than the Handler acts on.
func PayloadOrigin[P any](
	principalType directoryspec.PrincipalType, did func(*P) string,
) Origin {
	return func(event Event) (Principal, bool) {
		payload := new(P)
		if DecodePayload(event, payload) != nil {
			return Principal{}, false
		}
		parsed, err := dbvalue.ParseUUID(did(payload))
		if err != nil {
			return Principal{}, false
		}
		return Principal{Type: principalType, DID: parsed}, true
	}
}

type registration struct {
	handler Handler
	origin  Origin
	// shardDestination is true for a kind addressed to a country_shard and
	// false for one addressed to a principal; an event of the other form is
	// refused.
	shardDestination bool
	// watermarkKind names the watermark this kind advances; it is the kind
	// itself unless ShareWatermark joined it to another.
	watermarkKind federationspec.EventKind
	// localOriginMayBeGone accepts an event of this tenant whose origin has no
	// row left, when this tenant holds the source number.
	localOriginMayBeGone bool
}

// Registry maps event kinds to their receiver handlers.
type Registry struct {
	kinds map[federationspec.EventKind]registration
}

func NewRegistry() *Registry {
	return &Registry{kinds: map[federationspec.EventKind]registration{}}
}

// Register panics on an invalid or duplicate kind: both are programming
// errors found at startup. The receiver runs handler only once origin's
// principal is proven homed at the tenant that sent the event.
func (r *Registry) Register(
	kind federationspec.EventKind, handler Handler, origin Origin,
) {
	if !federationspec.IsEventKind(kind) || handler == nil || origin == nil {
		panic(fmt.Sprintf("invalid federation event registration %q", kind))
	}
	if _, exists := r.kinds[kind]; exists {
		panic(fmt.Sprintf("duplicate federation event kind %q", kind))
	}
	r.kinds[kind] = registration{handler: handler, origin: origin, watermarkKind: kind}
}

// RegisterShardDestination is Register for a kind whose events are addressed
// to a country_shard: the handler applies the event for every account of the
// number that it concerns, and the watermark is kept for the number and
// aggregate, not for a principal.
func (r *Registry) RegisterShardDestination(
	kind federationspec.EventKind, handler Handler, origin Origin,
) {
	r.Register(kind, handler, origin)
	entry := r.kinds[kind]
	entry.shardDestination = true
	r.kinds[kind] = entry
}

// AllowLocalOriginGone is for a kind that reports that its origin account is
// gone. A tenant's own outbox proves its notice when the account's row is
// deleted and the tenant still holds the source number; an existing row of
// another number is still refused.
func (r *Registry) AllowLocalOriginGone(kind federationspec.EventKind) {
	entry, ok := r.kinds[kind]
	if !ok {
		panic(fmt.Sprintf("unregistered federation event kind %q", kind))
	}
	entry.localOriginMayBeGone = true
	r.kinds[kind] = entry
}

// ShareWatermark makes kind advance and honor the per-aggregate watermark of
// with, so one older event of either kind is superseded by a newer event of
// the other. Use it when one kind ends what the other projects: a late change
// must not recreate what a removal deleted. Both kinds must be registered.
func (r *Registry) ShareWatermark(kind, with federationspec.EventKind) {
	entry, ok := r.kinds[kind]
	target, targetOK := r.kinds[with]
	if !ok || !targetOK || kind == with {
		panic(fmt.Sprintf("invalid federation watermark sharing %q with %q", kind, with))
	}
	entry.watermarkKind = target.watermarkKind
	r.kinds[kind] = entry
}

// Kinds returns every registered kind, in order.
func (r *Registry) Kinds() []federationspec.EventKind {
	return slices.Sorted(maps.Keys(r.kinds))
}

func (r *Registry) registration(
	kind federationspec.EventKind,
) (registration, bool) {
	if r == nil {
		return registration{}, false
	}
	entry, ok := r.kinds[kind]
	return entry, ok
}

// Outgoing is one event a write transaction enqueues.
type Outgoing struct {
	Kind federationspec.EventKind
	// Destination is the principal whose home tenant receives the event. Set
	// DestinationCountryShardID instead to address a number, which the relay
	// reaches without a directory lookup; exactly one of them is set.
	Destination               Principal
	DestinationCountryShardID int32
	// AggregateType, AggregateID, and AggregateVersion name the authoritative
	// change. The version must increase with every change of the aggregate
	// the receiver projects; when the changed entity has no version of its
	// own, use a smaller aggregate that does.
	AggregateType    federationspec.AggregateType
	AggregateID      string
	AggregateVersion int64
	// Payload is the kind's JSON object. Never put a secret in it.
	Payload any
}

// Enqueue inserts the event into the outbox through q, which must run in the
// transaction that commits the change it reports and that change's audit
// event. Delivery starts once that transaction commits.
func Enqueue(ctx context.Context, q sqlc.Querier, event Outgoing) (pgtype.UUID, error) {
	if !federationspec.IsEventKind(event.Kind) ||
		!validDestination(event.Destination, event.DestinationCountryShardID) ||
		!federationspec.IsAggregateType(event.AggregateType) ||
		!federationspec.IsAggregateID(event.AggregateID) ||
		event.AggregateVersion < 1 {
		return pgtype.UUID{}, fmt.Errorf("invalid federation event %q", event.Kind)
	}
	payload, err := json.Marshal(event.Payload)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("encode federation event payload: %w", err)
	}
	if !federationspec.IsJSONObject(payload) {
		return pgtype.UUID{}, fmt.Errorf("federation event payload is not an object")
	}
	eventID, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		return pgtype.UUID{}, err
	}
	if err := q.CreateFederationOutboxEvent(ctx,
		sqlc.CreateFederationOutboxEventParams{
			EventID: eventID, Kind: string(event.Kind),
			DestinationPrincipalType: destinationType(
				event.Destination, event.DestinationCountryShardID,
			),
			DestinationPrincipalDid: event.Destination.DID,
			DestinationCountryShardID: pgtype.Int4{
				Int32: event.DestinationCountryShardID,
				Valid: event.DestinationCountryShardID != 0,
			},
			AggregateType:    string(event.AggregateType),
			AggregateID:      event.AggregateID,
			AggregateVersion: event.AggregateVersion,
			PayloadBytes:     payload,
		}); err != nil {
		return pgtype.UUID{}, fmt.Errorf("enqueue federation event: %w", err)
	}
	return eventID, nil
}

// EnqueueAll is Enqueue for several events in one statement.
func EnqueueAll(ctx context.Context, q sqlc.Querier, outgoing []Outgoing) error {
	if len(outgoing) == 0 {
		return nil
	}
	var params sqlc.CreateFederationOutboxEventsParams
	for _, event := range outgoing {
		if !federationspec.IsEventKind(event.Kind) ||
			!validDestination(event.Destination, event.DestinationCountryShardID) ||
			!federationspec.IsAggregateType(event.AggregateType) ||
			!federationspec.IsAggregateID(event.AggregateID) ||
			event.AggregateVersion < 1 {
			return fmt.Errorf("invalid federation event %q", event.Kind)
		}
		payload, err := json.Marshal(event.Payload)
		if err != nil {
			return fmt.Errorf("encode federation event payload: %w", err)
		}
		if !federationspec.IsJSONObject(payload) {
			return fmt.Errorf("federation event payload is not an object")
		}
		eventID, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			return err
		}
		params.EventIds = append(params.EventIds, eventID)
		params.Kinds = append(params.Kinds, string(event.Kind))
		params.DestinationPrincipalTypes = append(params.DestinationPrincipalTypes,
			destinationType(event.Destination, event.DestinationCountryShardID))
		params.DestinationPrincipalDids = append(params.DestinationPrincipalDids,
			event.Destination.DID)
		params.DestinationCountryShardIds = append(
			params.DestinationCountryShardIds, event.DestinationCountryShardID)
		params.AggregateTypes = append(params.AggregateTypes, string(event.AggregateType))
		params.AggregateIds = append(params.AggregateIds, event.AggregateID)
		params.AggregateVersions = append(params.AggregateVersions, event.AggregateVersion)
		params.Payloads = append(params.Payloads, payload)
	}
	inserted, err := q.CreateFederationOutboxEvents(ctx, params)
	if err != nil {
		return fmt.Errorf("enqueue federation events: %w", err)
	}
	if inserted != int64(len(outgoing)) {
		return fmt.Errorf("enqueued %d of %d federation events", inserted, len(outgoing))
	}
	return nil
}

var (
	// ErrEventConflict reports an event id already received for another
	// event: a protocol error that redelivery cannot fix.
	ErrEventConflict = errors.New("federation event id reused for another event")
	// ErrMisdirected reports a destination principal this tenant does not
	// home under the destination number, or a number that it does not hold;
	// nothing was recorded.
	ErrMisdirected = errors.New("federation event destination not homed here")
	// ErrUnsupportedKind reports a kind this tenant has no handler for;
	// nothing was recorded.
	ErrUnsupportedKind = errors.New("federation event kind not supported")
	// ErrWrongDestinationForm reports an event of a kind that takes principal
	// destinations addressed to a country_shard, or the reverse; nothing was
	// recorded.
	ErrWrongDestinationForm = errors.New("federation event destination form not supported for its kind")
	// ErrOriginMismatch reports an event whose origin principal does not have
	// the source number, or whose source number the sending tenant does not
	// hold: a refusal that redelivery cannot change; nothing was recorded.
	ErrOriginMismatch = errors.New("federation event origin not homed at its source")
)

// digest identifies an event's content at the receiver. The payload is
// re-encoded canonically so relaying it never changes the digest.
func digest(event Event) ([]byte, error) {
	canonical, err := meshwire.Canonical(event.Payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.New()
	destinationType, destination := shardDestinationType, ""
	if event.Destination != (Principal{}) {
		destinationType = string(event.Destination.Type)
		destination = dbvalue.FormatUUID(event.Destination.DID)
	}
	for _, part := range []string{
		string(event.Kind),
		strconv.Itoa(int(event.SourceCountryShardID)),
		strconv.Itoa(int(event.DestinationCountryShardID)),
		destinationType, destination,
		string(event.AggregateType), event.AggregateID,
	} {
		sum.Write([]byte(part + "\x00"))
	}
	_ = binary.Write(sum, binary.BigEndian, event.AggregateVersion)
	sum.Write(canonical)
	return sum.Sum(nil), nil
}

// wireRequest is what the deliverer hands to the relay, which adds the
// destination number of an event to one account.
func wireRequest(event Event) federationspec.RelayEventRequest {
	var number *directoryspec.CountryShardID
	if event.Destination == (Principal{}) {
		id := directoryspec.CountryShardID(event.DestinationCountryShardID)
		number = &id
	}
	return federationspec.RelayEventRequest{
		EventEnvelope: federationspec.EventEnvelope{
			EventID: federationspec.EventID(dbvalue.FormatUUID(event.EventID)),
			Kind:    event.Kind,
			SourceCountryShardID: directoryspec.CountryShardID(
				event.SourceCountryShardID,
			),
			DestinationPrincipalType: event.Destination.Type,
			DestinationPrincipalDID:  principalDID(event.Destination),
			AggregateType:            event.AggregateType,
			AggregateID:              event.AggregateID,
			AggregateVersion:         event.AggregateVersion,
			Payload:                  event.Payload,
		},
		DestinationCountryShardID: number,
	}
}

func principalDID(principal Principal) directoryspec.PrincipalDID {
	if !principal.DID.Valid {
		return ""
	}
	return directoryspec.PrincipalDID(dbvalue.FormatUUID(principal.DID))
}

// FromWire converts a validated mesh request into the event a Receiver
// applies for sourceTenantID.
func FromWire(
	request federationspec.DeliverEventRequest, sourceTenantID string,
) (Event, error) {
	eventID, err := dbvalue.ParseUUID(string(request.EventID))
	if err != nil {
		return Event{}, err
	}
	var destination Principal
	if request.DestinationPrincipalDID != "" {
		did, err := dbvalue.ParseUUID(string(request.DestinationPrincipalDID))
		if err != nil {
			return Event{}, err
		}
		destination = Principal{Type: request.DestinationPrincipalType, DID: did}
	}
	return Event{
		EventID: eventID, SourceTenantID: sourceTenantID, Kind: request.Kind,
		SourceCountryShardID:      int32(request.SourceCountryShardID),
		Destination:               destination,
		DestinationCountryShardID: int32(request.DestinationCountryShardID),
		AggregateType:             request.AggregateType, AggregateID: request.AggregateID,
		AggregateVersion: request.AggregateVersion, Payload: request.Payload,
	}, nil
}
