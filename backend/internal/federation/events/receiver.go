package events

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
	"backend/internal/shardtx"
)

// Locator decides whether this tenant homes a principal. CountryShard is the
// principal's number here, or 0 for a principal that another tenant homes.
type Locator interface {
	CountryShard(context.Context, *sqlc.Queries, Principal) (int32, error)
}

// DatabaseLocator treats a principal row in this tenant's database as proof
// that this tenant is its home.
type DatabaseLocator struct{}

func (DatabaseLocator) CountryShard(
	ctx context.Context, q *sqlc.Queries, principal Principal,
) (int32, error) {
	return q.GetLocalFederationPrincipalShard(ctx,
		sqlc.GetLocalFederationPrincipalShardParams{
			PrincipalType: string(principal.Type),
			PrincipalDid:  principal.DID,
		})
}

// PrincipalDirectory is the global directory's resolve-principal;
// directoryclient.Client satisfies it.
type PrincipalDirectory interface {
	ResolvePrincipal(
		context.Context, directoryspec.ResolvePrincipalRequest,
	) (directoryclient.PrincipalRoute, *problem.Details, error)
}

type ReceiverConfig struct {
	Pool     *pgxpool.Pool
	TenantID string
	// Source names the process in audit events: mesh-api or workers.
	Source   string
	Registry *Registry
	// Locator defaults to DatabaseLocator.
	Locator Locator
	// Directory proves where the origin of an event from another tenant is
	// homed. Only mesh-api, which receives such events, needs it.
	Directory PrincipalDirectory
	// Shards tells which country_shards this tenant holds, for events
	// addressed to a number.
	Shards ShardTable
}

// ShardTable answers which tenant holds a number; countryshards.Table
// satisfies it.
type ShardTable interface {
	Tenant(directoryspec.CountryShardID) (directoryspec.TenantID, bool)
}

// originHome is where the directory homes a remote event's origin, resolved
// before the receiving transaction opens.
type originHome struct {
	principal Principal
	tenantID  string
	found     bool
	err       error
}

// Receiver applies events at their destination tenant and keeps the inbox,
// so each event id is recorded once and an older aggregate version never
// overwrites a newer one.
type Receiver struct {
	config ReceiverConfig
}

func NewReceiver(config ReceiverConfig) *Receiver {
	if config.Locator == nil {
		config.Locator = DatabaseLocator{}
	}
	return &Receiver{config: config}
}

// CountryShard is principal's number in this tenant, or 0 for a principal that
// this tenant does not home.
func (r *Receiver) CountryShard(
	ctx context.Context, principal Principal,
) (int32, error) {
	return r.config.Locator.CountryShard(ctx, sqlc.New(r.config.Pool), principal)
}

// HoldsShard reports whether this tenant holds number.
func (r *Receiver) HoldsShard(number int32) bool {
	tenant, known := r.config.Shards.Tenant(
		directoryspec.CountryShardID(number),
	)
	return known && string(tenant) == r.config.TenantID
}

// Receive applies event in its own transaction, which names the number of the
// destination account. The origin of an event from another tenant is resolved
// first, so no transaction is held across the directory call.
func (r *Receiver) Receive(
	ctx context.Context, event Event,
) (federationspec.EventDeliveryOutcome, error) {
	return r.receive(ctx, event, r.resolveOrigin(ctx, event))
}

// Received is the answer for one event of ReceiveBatch: an outcome, or the
// error that recorded and applied nothing.
type Received struct {
	Outcome federationspec.EventDeliveryOutcome
	Err     error
}

// maxDirectoryLookups bounds the concurrent directory calls of one batch.
const maxDirectoryLookups = 8

// ReceiveBatch applies each event in a transaction of its own, in order, so
// one refused or failing event never affects another. It resolves each
// distinct origin principal once, before any transaction opens, and returns
// one answer for each event.
func (r *Receiver) ReceiveBatch(ctx context.Context, events []Event) []Received {
	homes := r.resolveOrigins(ctx, events)
	received := make([]Received, len(events))
	for i, event := range events {
		var home *originHome
		if principal, ok := r.originOf(event); ok {
			home = homes[principal]
		}
		outcome, err := r.receive(ctx, event, home)
		received[i] = Received{Outcome: outcome, Err: err}
	}
	return received
}

func (r *Receiver) receive(
	ctx context.Context, event Event, home *originHome,
) (federationspec.EventDeliveryOutcome, error) {
	// A destination that is not homed here has the number 0; such an event
	// writes nothing.
	var number int32
	if event.DestinationCountryShardID == 0 {
		var err error
		number, err = r.CountryShard(ctx, event.Destination)
		if err != nil {
			return "", fmt.Errorf("locate federation event destination: %w", err)
		}
	} else if r.HoldsShard(event.DestinationCountryShardID) {
		number = event.DestinationCountryShardID
	}
	tx, err := shardtx.Begin(ctx, r.config.Pool, number)
	if err != nil {
		return "", fmt.Errorf("begin federation event: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	outcome, err := r.receiveInTx(ctx, tx, event, home)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit federation event: %w", err)
	}
	return outcome, nil
}

// originOf names the principal an event from another tenant reports on, or
// false for an event that needs no directory lookup: one from this tenant
// (checked against the local database in its transaction), of an
// unregistered kind, or naming no valid origin.
func (r *Receiver) originOf(event Event) (Principal, bool) {
	if event.SourceTenantID == r.config.TenantID {
		return Principal{}, false
	}
	entry, ok := r.config.Registry.registration(event.Kind)
	if !ok {
		return Principal{}, false
	}
	principal, ok := entry.origin(event)
	return principal, ok && principal.valid()
}

// resolveOrigin looks up where the directory homes the origin of an event
// from another tenant.
func (r *Receiver) resolveOrigin(ctx context.Context, event Event) *originHome {
	principal, ok := r.originOf(event)
	if !ok {
		return nil
	}
	return r.lookupOrigin(ctx, principal)
}

// resolveOrigins looks up each distinct origin principal of the events once,
// concurrently up to maxDirectoryLookups.
func (r *Receiver) resolveOrigins(
	ctx context.Context, events []Event,
) map[Principal]*originHome {
	var principals []Principal
	homes := map[Principal]*originHome{}
	for _, event := range events {
		principal, ok := r.originOf(event)
		if _, seen := homes[principal]; ok && !seen {
			homes[principal] = nil
			principals = append(principals, principal)
		}
	}
	found := make([]*originHome, len(principals))
	ForEach(maxDirectoryLookups, len(principals), func(i int) {
		found[i] = r.lookupOrigin(ctx, principals[i])
	})
	for i, principal := range principals {
		homes[principal] = found[i]
	}
	return homes
}

func (r *Receiver) lookupOrigin(
	ctx context.Context, principal Principal,
) *originHome {
	home := &originHome{principal: principal}
	if r.config.Directory == nil {
		home.err = errors.New("no directory to locate the event origin")
		return home
	}
	resolved, details, err := r.config.Directory.ResolvePrincipal(ctx,
		directoryspec.ResolvePrincipalRequest{
			PrincipalType: principal.Type,
			PrincipalDID: directoryspec.PrincipalDID(
				dbvalue.FormatUUID(principal.DID),
			),
		})
	switch {
	case err != nil:
		home.err = fmt.Errorf("resolve federation event origin: %w", err)
	case details != nil &&
		details.Type == coordinatorproblem.DirectoryEntryNotFoundError.Type:
	case details != nil:
		home.err = fmt.Errorf("resolve federation event origin: %s",
			details.Type)
	default:
		home.tenantID, home.found = string(resolved.HomeTenantID), true
	}
	return home
}

// ForEach runs fn(0) through fn(count-1), at most limit at a time, and
// returns when all are done. Each call must write only its own slot of any
// shared result.
func ForEach(limit, count int, fn func(i int)) {
	var group sync.WaitGroup
	slots := make(chan struct{}, max(1, limit))
	for i := range count {
		slots <- struct{}{}
		group.Add(1)
		go func() {
			defer group.Done()
			defer func() { <-slots }()
			fn(i)
		}()
	}
	group.Wait()
}

// originHomed reports whether the event's origin is homed at the tenant
// that sent it: this tenant's database proves a local origin, the directory
// a remote one.
func (r *Receiver) originHomed(
	ctx context.Context, q *sqlc.Queries, event Event, entry registration,
	home *originHome,
) error {
	origin, ok := entry.origin(event)
	if !ok || !origin.valid() {
		return fmt.Errorf("federation event %s names no origin", event.Kind)
	}
	if event.SourceTenantID == r.config.TenantID {
		number, err := r.config.Locator.CountryShard(ctx, q, origin)
		if err != nil {
			return fmt.Errorf("locate federation event origin: %w", err)
		}
		if number == 0 {
			return ErrOriginMismatch
		}
		return nil
	}
	if home == nil || home.principal != origin {
		return errors.New("federation event origin not resolved")
	}
	if home.err != nil {
		return home.err
	}
	if !home.found || home.tenantID != event.SourceTenantID {
		return ErrOriginMismatch
	}
	return nil
}

// receiveInTx writes nothing when it returns an error or a duplicate, so a
// caller may keep tx for its own writes or route the event elsewhere. home is
// nil for an event from this tenant. After an apply it leaves tx naming the
// destination's number.
func (r *Receiver) receiveInTx(
	ctx context.Context, tx pgx.Tx, event Event, home *originHome,
) (federationspec.EventDeliveryOutcome, error) {
	event.TenantID = r.config.TenantID
	if !validDestination(event.Destination, event.DestinationCountryShardID) {
		return "", fmt.Errorf("invalid federation event destination")
	}
	q := sqlc.New(tx)
	// Serializes duplicate deliveries of one event, so the receipt read
	// below sees any concurrent first delivery.
	if err := q.LockIdempotency(ctx,
		"federation-event:"+dbvalue.FormatUUID(event.EventID)); err != nil {
		return "", fmt.Errorf("lock federation event: %w", err)
	}
	eventDigest, err := digest(event)
	if err != nil {
		return "", err
	}
	receipt, err := q.GetFederationInboxReceipt(ctx, event.EventID)
	if err == nil {
		if receipt.SourceTenantID != event.SourceTenantID ||
			receipt.Kind != string(event.Kind) ||
			receipt.AggregateType != string(event.AggregateType) ||
			receipt.AggregateID != event.AggregateID ||
			receipt.AggregateVersion != event.AggregateVersion ||
			!bytes.Equal(receipt.PayloadDigest, eventDigest) {
			return "", ErrEventConflict
		}
		return federationspec.EventDuplicate, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("read federation inbox receipt: %w", err)
	}
	toShard := event.DestinationCountryShardID != 0
	number := event.DestinationCountryShardID
	if toShard {
		if !r.HoldsShard(number) {
			return "", ErrMisdirected
		}
	} else {
		number, err = r.config.Locator.CountryShard(ctx, q, event.Destination)
		if err != nil {
			return "", fmt.Errorf("locate federation event destination: %w", err)
		}
		if number == 0 {
			return "", ErrMisdirected
		}
	}
	entry, ok := r.config.Registry.registration(event.Kind)
	if !ok {
		return "", ErrUnsupportedKind
	}
	if entry.shardDestination != toShard {
		return "", ErrWrongDestinationForm
	}
	if err := r.originHomed(ctx, q, event, entry, home); err != nil {
		return "", err
	}
	// TEMPORARY(T33): a local delivery may share tx with the sender's rows.
	if err := shardtx.Use(ctx, tx, number); err != nil {
		return "", err
	}
	applied := true
	if err := r.advanceWatermark(ctx, q, event, entry); errors.Is(err, pgx.ErrNoRows) {
		applied = false
	} else if err != nil {
		return "", fmt.Errorf("advance federation event watermark: %w", err)
	}
	if applied {
		if err := entry.handler(ctx, tx, event); err != nil {
			return "", fmt.Errorf("federation event %s: %w", event.Kind, err)
		}
	}
	// TEMPORARY(T33): a handler that wrote a second local account's rows left
	// its number named.
	if err := shardtx.Use(ctx, tx, number); err != nil {
		return "", err
	}
	if err := q.RecordFederationInboxReceipt(ctx,
		sqlc.RecordFederationInboxReceiptParams{
			TenantID: r.config.TenantID, Source: r.config.Source,
			EventID: event.EventID, SourceTenantID: event.SourceTenantID,
			Kind:          string(event.Kind),
			AggregateType: string(event.AggregateType),
			AggregateID:   event.AggregateID, AggregateVersion: event.AggregateVersion,
			PayloadDigest: eventDigest, Applied: applied,
		}); err != nil {
		return "", fmt.Errorf("record federation inbox receipt: %w", err)
	}
	if !applied {
		return federationspec.EventSuperseded, nil
	}
	return federationspec.EventApplied, nil
}

// advanceWatermark returns pgx.ErrNoRows when a version of the aggregate at
// least as new was already applied. The watermark is kept for the destination
// principal, or for the number when the event is addressed to one.
func (r *Receiver) advanceWatermark(
	ctx context.Context, q *sqlc.Queries, event Event, entry registration,
) error {
	if event.DestinationCountryShardID != 0 {
		_, err := q.AdvanceFederationShardEventWatermark(ctx,
			sqlc.AdvanceFederationShardEventWatermarkParams{
				Kind:             string(entry.watermarkKind),
				AggregateType:    string(event.AggregateType),
				AggregateID:      event.AggregateID,
				AggregateVersion: event.AggregateVersion,
			})
		return err
	}
	_, err := q.AdvanceFederationEventWatermark(ctx,
		sqlc.AdvanceFederationEventWatermarkParams{
			Kind:                    string(entry.watermarkKind),
			DestinationPrincipalDid: event.Destination.DID,
			AggregateType:           string(event.AggregateType),
			AggregateID:             event.AggregateID,
			AggregateVersion:        event.AggregateVersion,
		})
	return err
}
