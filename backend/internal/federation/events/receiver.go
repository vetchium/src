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

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/msgcheck"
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

type ReceiverConfig struct {
	Pool     *pgxpool.Pool
	TenantID string
	// Source names the process in audit events: mesh-api or workers.
	Source   string
	Registry *Registry
	// Locator defaults to DatabaseLocator.
	Locator Locator
	// Directory proves the number of the origin of an event from another
	// tenant. Only mesh-api, which receives such events, needs it.
	Directory msgcheck.Directory
	// Shards tells which tenant holds a number.
	Shards msgcheck.Table
}

// proof is what the receiver learns about the numbers of an event from another
// tenant (CS-MSG-002 and CS-MSG-003) before it opens a transaction. An error
// means that it cannot tell.
type proof struct {
	// destinationHeld is whether this tenant holds the destination number.
	destinationHeld bool
	destinationErr  error
	// sourceHeld is whether the sending tenant holds the source number.
	sourceHeld bool
	sourceErr  error
	// originNumbered is whether the origin principal has the source number.
	originNumbered bool
	originErr      error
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

// HoldsShard reports whether this tenant's copy of the table gives it number.
func (r *Receiver) HoldsShard(number int32) bool {
	tenant, known := r.config.Shards.Tenant(
		directoryspec.CountryShardID(number),
	)
	return known && string(tenant) == r.config.TenantID
}

// Receive applies event in its own transaction, which names the number of the
// destination. The numbers of an event from another tenant are checked first,
// so no transaction is held across a directory call.
func (r *Receiver) Receive(
	ctx context.Context, event Event,
) (federationspec.EventDeliveryOutcome, error) {
	return r.receive(ctx, event, r.prove(ctx, []Event{event})[0])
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
// one refused or failing event never affects another. Before any transaction
// opens it loads the table at most once and looks up each distinct origin
// principal once. It returns one answer for each event.
func (r *Receiver) ReceiveBatch(ctx context.Context, events []Event) []Received {
	proofs := r.prove(ctx, events)
	received := make([]Received, len(events))
	for i, event := range events {
		outcome, err := r.receive(ctx, event, proofs[i])
		received[i] = Received{Outcome: outcome, Err: err}
	}
	return received
}

// prove checks the numbers of the events from other tenants. The answer of an
// event from this tenant is nil: its transaction checks the local database.
func (r *Receiver) prove(ctx context.Context, events []Event) []*proof {
	checker := msgcheck.New(r.config.Shards, r.config.Directory)
	type account struct {
		principal Principal
		number    int32
	}
	var accounts []account
	asked := map[account][]*proof{}
	proofs := make([]*proof, len(events))
	for i, event := range events {
		if event.SourceTenantID == r.config.TenantID {
			continue
		}
		proved := &proof{}
		proofs[i] = proved
		proved.destinationHeld, proved.destinationErr = checker.Holds(
			ctx, event.DestinationCountryShardID, r.config.TenantID,
		)
		proved.sourceHeld, proved.sourceErr = checker.Holds(
			ctx, event.SourceCountryShardID, event.SourceTenantID,
		)
		if !proved.sourceHeld {
			continue
		}
		entry, ok := r.config.Registry.registration(event.Kind)
		if !ok {
			continue
		}
		principal, ok := entry.origin(event)
		if !ok || !principal.valid() {
			continue
		}
		key := account{principal, event.SourceCountryShardID}
		if _, seen := asked[key]; !seen {
			accounts = append(accounts, key)
		}
		asked[key] = append(asked[key], proved)
	}
	ForEach(maxDirectoryLookups, len(accounts), func(i int) {
		key := accounts[i]
		numbered, err := checker.HasNumber(
			ctx, key.principal.Type, key.principal.DID, key.number,
		)
		for _, proved := range asked[key] {
			proved.originNumbered, proved.originErr = numbered, err
		}
	})
	return proofs
}

func (r *Receiver) receive(
	ctx context.Context, event Event, proved *proof,
) (federationspec.EventDeliveryOutcome, error) {
	// The transaction of an event for a destination that is not homed here
	// names the number 0; such an event writes nothing.
	var number int32
	if event.Destination != (Principal{}) {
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
	outcome, err := r.receiveInTx(ctx, tx, event, proved)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit federation event: %w", err)
	}
	return outcome, nil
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

// originNumbered reports whether the event's origin has the source number:
// this tenant's database proves a local origin, proved a remote one.
func (r *Receiver) originNumbered(
	ctx context.Context, q *sqlc.Queries, event Event, entry registration,
	proved *proof,
) error {
	origin, ok := entry.origin(event)
	if !ok || !origin.valid() {
		return fmt.Errorf("federation event %s names no origin", event.Kind)
	}
	if proved == nil {
		number, err := r.config.Locator.CountryShard(ctx, q, origin)
		if err != nil {
			return fmt.Errorf("locate federation event origin: %w", err)
		}
		if number == 0 || number != event.SourceCountryShardID {
			return ErrOriginMismatch
		}
		return nil
	}
	if proved.originErr != nil {
		return proved.originErr
	}
	if !proved.originNumbered {
		return ErrOriginMismatch
	}
	return nil
}

// receiveInTx writes nothing when it returns an error or a duplicate, so a
// caller may keep tx for its own writes or route the event elsewhere. proved is
// nil for an event from this tenant. After an apply it leaves tx naming the
// destination's number.
func (r *Receiver) receiveInTx(
	ctx context.Context, tx pgx.Tx, event Event, proved *proof,
) (federationspec.EventDeliveryOutcome, error) {
	event.TenantID = r.config.TenantID
	toShard := event.Destination == (Principal{})
	number := event.DestinationCountryShardID
	if number <= 0 || (!toShard && !event.Destination.valid()) {
		return "", fmt.Errorf("invalid federation event destination")
	}
	if (proved == nil) != (event.SourceTenantID == r.config.TenantID) {
		return "", fmt.Errorf("federation event source not checked")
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
	// Only the tenant that holds the source number learns of a receipt, and
	// no refusal comes before that is known.
	if proved != nil {
		if proved.sourceErr != nil {
			return "", proved.sourceErr
		}
		if !proved.sourceHeld {
			return "", ErrOriginMismatch
		}
	}
	receipt, err := q.GetFederationInboxReceipt(ctx, event.EventID)
	if err == nil {
		if receipt.SourceCountryShardID != event.SourceCountryShardID ||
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
	if toShard {
		if proved != nil && proved.destinationErr != nil {
			return "", proved.destinationErr
		}
		held := r.HoldsShard(number)
		if proved != nil {
			held = proved.destinationHeld
		}
		if !held {
			return "", ErrMisdirected
		}
	} else {
		local, err := r.config.Locator.CountryShard(ctx, q, event.Destination)
		if err != nil {
			return "", fmt.Errorf("locate federation event destination: %w", err)
		}
		if local != number {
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
	if err := r.originNumbered(ctx, q, event, entry, proved); err != nil {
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
			EventID:              event.EventID,
			SourceCountryShardID: event.SourceCountryShardID,
			ActorTenantID:        event.SourceTenantID,
			Kind:                 string(event.Kind),
			AggregateType:        string(event.AggregateType),
			AggregateID:          event.AggregateID,
			AggregateVersion:     event.AggregateVersion,
			PayloadDigest:        eventDigest, Applied: applied,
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
	if event.Destination == (Principal{}) {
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
