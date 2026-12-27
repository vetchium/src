package events

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"

	"backend/internal/appconfig"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/metrics"
	"backend/internal/shardtx"
)

const (
	deliveryBatchSize = 100
	// A lease outlives one whole batch: the local applies, which stop after a
	// third of it, then the relay call, bounded by
	// meshAPIServer.eventBatchTimeout (30s), then the settling commits. It
	// only expires after a worker stopped mid-delivery.
	defaultLeaseTTL = appconfig.FederationEventLease
	// Retries back off to five minutes; from this attempt on, about twenty
	// minutes after the first, every failure is logged for alerting.
	stalledAttempts = 10
	// defaultMaxAge is the delivery age limit when none is configured; the
	// shipped configs set workers.federationEventMaxAge to the same value.
	defaultMaxAge = 30 * 24 * time.Hour
)

type DelivererConfig struct {
	Pool     *pgxpool.Pool
	TenantID string
	// Receiver applies events whose destination this tenant homes.
	Receiver *Receiver
	Relay    Relay
	Log      *slog.Logger
	// LeaseTTL defaults to appconfig.FederationEventLease.
	LeaseTTL time.Duration
	// MaxAge is the age after which an undelivered event is marked failed
	// instead of retried, so a receiver that pruned its receipt and watermark
	// never sees it. It defaults to 30 days.
	MaxAge time.Duration
	Now    func() time.Time
}

// Deliverer drains this tenant's outbox: at least once, with bounded
// exponential backoff, to the destination principal's home tenant. Several
// Deliverers may run at once; each claims its own rows.
type Deliverer struct {
	config  DelivererConfig
	queries *sqlc.Queries
}

func NewDeliverer(config DelivererConfig) *Deliverer {
	if config.Log == nil {
		config.Log = slog.New(slog.DiscardHandler)
	}
	if config.LeaseTTL <= 0 {
		config.LeaseTTL = defaultLeaseTTL
	}
	if config.MaxAge <= 0 {
		config.MaxAge = defaultMaxAge
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Deliverer{config: config, queries: sqlc.New(config.Pool)}
}

// Deliver delivers batches of due events, without a pause while a number has
// more, and returns how many events were delivered. A failed attempt is
// scheduled for retry, not returned as an error; errors are database
// failures. A number that cannot be claimed does not stop the others.
func (d *Deliverer) Deliver(ctx context.Context) (int, error) {
	queue, err := d.due(ctx)
	if err != nil {
		return 0, err
	}
	delivered := 0
	var failures []error
	for len(queue.numbers) > 0 && ctx.Err() == nil {
		batch, err := d.deliverBatch(ctx, &queue)
		delivered += batch.delivered
		if batch.claimErr != nil {
			failures = append(failures, batch.claimErr)
		}
		if err != nil {
			failures = append(failures, err)
			break
		}
	}
	return delivered, errors.Join(failures...)
}

type batchResult struct {
	claimed, delivered, retried, failed int
	// claimErr is the failure to claim for some number.
	claimErr error
}

// disposition is what became of one claimed event.
type disposition struct {
	outcome federationspec.EventDeliveryOutcome
	// fail stops delivery for good, for the reason; otherwise a blank outcome
	// schedules a retry for the reason.
	fail   bool
	reason string
	// deferred leaves a local event untouched because the batch spent its
	// share of the lease; its lease expires and a later claim takes it.
	deferred bool
}

func (d disposition) delivered() bool { return d.outcome != "" }

type claimedEvent struct {
	row   sqlc.ClaimFederationOutboxEventsRow
	event Event
}

// deliverBatch claims one batch and settles every claimed event.
//
//vetchium:multiple-commits commits the claim, then each local event with its destination's number, then the outcomes with the senders' numbers
func (d *Deliverer) deliverBatch(
	ctx context.Context, queue *dueQueue,
) (batchResult, error) {
	leaseToken, err := dbvalue.NewUUID()
	if err != nil {
		return batchResult{}, err
	}
	rows, claimErr := d.claim(ctx, queue, leaseToken)
	result := batchResult{claimed: len(rows), claimErr: claimErr}
	if len(rows) == 0 {
		return result, nil
	}
	metrics.ObserveFederationBatch(len(rows))
	// Oldest first, so events of one aggregate usually arrive in version
	// order; the watermark keeps any other order correct.
	slices.SortFunc(rows, func(a, b sqlc.ClaimFederationOutboxEventsRow) int {
		return cmp.Or(
			a.CreatedAt.Time.Compare(b.CreatedAt.Time),
			bytes.Compare(a.EventID.Bytes[:], b.EventID.Bytes[:]),
		)
	})
	claims := make([]claimedEvent, len(rows))
	for i, row := range rows {
		claims[i] = claimedEvent{row: row, event: Event{
			EventID: row.EventID, SourceTenantID: d.config.TenantID,
			Kind: federationspec.EventKind(row.Kind),
			// The row carries the sender's number.
			SourceCountryShardID:      row.CountryShardID,
			Destination:               claimedDestination(row),
			DestinationCountryShardID: row.DestinationCountryShardID.Int32,
			AggregateType:             federationspec.AggregateType(row.AggregateType),
			AggregateID:               row.AggregateID,
			AggregateVersion:          row.AggregateVersion,
			Payload:                   row.PayloadBytes,
		}}
	}

	settled := make([]disposition, len(claims))
	now := d.config.Now()
	for i, claim := range claims {
		if now.Sub(claim.row.CreatedAt.Time) > d.config.MaxAge {
			settled[i] = disposition{fail: true, reason: "event older than the delivery age limit"}
		}
	}
	remote := d.deliverLocally(
		ctx, claims, settled, now.Add(d.config.LeaseTTL/3),
	)
	if len(remote) > 0 {
		d.deliverRemotely(ctx, claims, remote, settled)
	}

	var completed, retried []int
	for i, outcome := range settled {
		switch {
		case outcome.delivered():
			completed = append(completed, i)
			result.delivered++
		case outcome.deferred:
		case outcome.fail:
			if err := d.fail(ctx, claims[i], leaseToken, outcome.reason); err != nil {
				return result, err
			}
			result.failed++
		default:
			retried = append(retried, i)
			result.retried++
		}
	}
	if err := d.completeDelivered(ctx, claims, completed, settled, leaseToken); err != nil {
		return result, err
	}
	if err := d.retry(ctx, claims, retried, settled, leaseToken); err != nil {
		return result, err
	}
	metrics.CountFederationEvents(metrics.FederationDelivered, result.delivered)
	metrics.CountFederationEvents(metrics.FederationFailed, result.failed)
	metrics.CountFederationEvents(metrics.FederationRetried, result.retried)
	d.config.Log.Info("federation event batch settled",
		"event", "federation_events_delivered", "claimed", result.claimed,
		"count", result.delivered, "retried", result.retried,
		"failed", result.failed)
	return result, nil
}

// dueQueue is the sender numbers of one run that still have due events, in the
// order of their turns. The run reads them once. It claims only events due at
// cutoff, so what it retries or what is enqueued meanwhile waits for the next
// run, and the run ends.
type dueQueue struct {
	numbers []int32
	cutoff  pgtype.Timestamptz
}

func (d *Deliverer) due(ctx context.Context) (dueQueue, error) {
	rows, err := d.queries.ListDueFederationOutboxShards(ctx)
	if err != nil {
		return dueQueue{}, fmt.Errorf("list due federation events: %w", err)
	}
	var queue dueQueue
	for _, row := range rows {
		queue.numbers = append(queue.numbers, row.CountryShardID)
		queue.cutoff = row.ListedAt
	}
	return queue, nil
}

// claim leases up to one batch of due events, in one transaction for each
// sender number. A number that filled the batch goes to the end of the queue,
// so a busy number does not hold back the others; one with nothing left, or one
// that fails, leaves it.
//
//vetchium:multiple-commits commits the claim of each sender number
func (d *Deliverer) claim(
	ctx context.Context, queue *dueQueue, leaseToken pgtype.UUID,
) ([]sqlc.ClaimFederationOutboxEventsRow, error) {
	var rows []sqlc.ClaimFederationOutboxEventsRow
	var failures []error
	for len(queue.numbers) > 0 && len(rows) < deliveryBatchSize {
		number := queue.numbers[0]
		queue.numbers = queue.numbers[1:]
		wanted := deliveryBatchSize - len(rows)
		claimed, err := shardtx.Statement(ctx, d.config.Pool, number,
			func(q *sqlc.Queries) ([]sqlc.ClaimFederationOutboxEventsRow, error) {
				return q.ClaimFederationOutboxEvents(ctx,
					sqlc.ClaimFederationOutboxEventsParams{
						CountryShardID: number, LeaseToken: leaseToken,
						LeasedUntil: dbvalue.Timestamp(
							d.config.Now().Add(d.config.LeaseTTL),
						),
						DueBefore: queue.cutoff, BatchSize: int32(wanted),
					})
			})
		if err != nil {
			failures = append(failures, fmt.Errorf(
				"claim federation events: %w", err))
			continue
		}
		rows = append(rows, claimed...)
		if len(claimed) == wanted {
			queue.numbers = append(queue.numbers, number)
		}
	}
	return rows, errors.Join(failures...)
}

// byNumber groups the claims at indexes by the sender number of their rows.
func byNumber(claims []claimedEvent, indexes []int) map[int32][]int {
	groups := map[int32][]int{}
	for _, i := range indexes {
		number := claims[i].row.CountryShardID
		groups[number] = append(groups[number], i)
	}
	return groups
}

// deliverLocally applies each event this tenant homes in a transaction of its
// own, so one failing event never rolls back another.
// It returns the indexes of the events homed elsewhere, which settled leaves
// for deliverRemotely; every local event is settled, or deferred once applyUntil
// has passed so the relay call and the settling commits fit in the lease.
func (d *Deliverer) deliverLocally(
	ctx context.Context, claims []claimedEvent,
	settled []disposition, applyUntil time.Time,
) []int {
	type destination struct {
		principal Principal
		number    int32
	}
	// The destination's number, or 0 for one that another tenant homes.
	local := map[destination]int32{}
	var remote []int
	for i, claim := range claims {
		if settled[i].fail {
			continue
		}
		key := destination{
			claim.event.Destination, claim.event.DestinationCountryShardID,
		}
		number, known := local[key]
		if !known {
			if key.principal != (Principal{}) {
				var err error
				number, err = d.config.Receiver.CountryShard(ctx, key.principal)
				if err != nil {
					settled[i] = disposition{reason: "locate destination: " + err.Error()}
					continue
				}
			} else {
				number = key.number
			}
			// A row of a number that left this tenant goes to its holder.
			if number != 0 {
				held, err := d.config.Receiver.HoldsShard(ctx, number)
				if err != nil {
					settled[i] = disposition{reason: "locate destination: " + err.Error()}
					continue
				}
				if !held {
					number = 0
				}
			}
			local[key] = number
		}
		if number == 0 {
			remote = append(remote, i)
			continue
		}
		if d.config.Now().After(applyUntil) {
			settled[i] = disposition{deferred: true}
			continue
		}
		claim.event.DestinationCountryShardID = number
		settled[i] = d.applyLocally(ctx, claim.event)
	}
	return remote
}

// applyLocally applies claim in a transaction that names the destination's
// number. Its outbox row, which has the sender's number, is completed in a
// later transaction; a redelivery after a stop between the two finds the inbox
// receipt and applies nothing. A refusal or an error is the event's
// disposition.
func (d *Deliverer) applyLocally(
	ctx context.Context, event Event,
) disposition {
	outcome, err := d.config.Receiver.Receive(ctx, event)
	switch {
	case errors.Is(err, ErrMisdirected):
		// The principal moved after it was located.
		return disposition{reason: err.Error()}
	case errors.Is(err, ErrEventConflict):
		return disposition{fail: true, reason: "event id conflict at destination"}
	case errors.Is(err, ErrOriginMismatch):
		return disposition{fail: true, reason: "event origin not homed here"}
	case errors.Is(err, ErrWrongDestinationForm):
		return disposition{fail: true, reason: err.Error()}
	case err != nil:
		return disposition{reason: err.Error()}
	}
	return disposition{outcome: outcome}
}

// claimedDestination is the principal of a claimed row, or the zero value for
// a row addressed to a country_shard.
func claimedDestination(row sqlc.ClaimFederationOutboxEventsRow) Principal {
	if row.DestinationCountryShardID.Valid {
		return Principal{}
	}
	return Principal{
		Type: directoryspec.PrincipalType(row.DestinationPrincipalType),
		DID:  row.DestinationPrincipalDid,
	}
}

// deliverRemotely sends the events at remote in one relay call and records
// each answer in settled.
func (d *Deliverer) deliverRemotely(
	ctx context.Context, claims []claimedEvent, remote []int,
	settled []disposition,
) {
	requests := make([]federationspec.RelayEventRequest, len(remote))
	for i, index := range remote {
		requests[i] = wireRequest(claims[index].event)
	}
	deliveries, err := d.config.Relay.DeliverBatch(ctx, requests)
	if err == nil && len(deliveries) != len(remote) {
		err = fmt.Errorf("relay answered %d of %d events",
			len(deliveries), len(remote))
	}
	for i, index := range remote {
		if err != nil {
			settled[index] = disposition{reason: err.Error()}
			continue
		}
		settled[index] = answer(deliveries[i])
	}
}

// answer classifies one relay answer: a receipt, a problem that redelivery
// cannot change, or anything else, which is retried.
func answer(delivery Delivery) disposition {
	switch {
	case delivery.Outcome != "":
		return disposition{outcome: delivery.Outcome}
	case delivery.Problem == nil:
		return disposition{reason: "relay gave no definite answer"}
	case delivery.Problem.Type == federationproblem.EventConflictError.Type:
		return disposition{fail: true, reason: "event id conflict at destination"}
	case delivery.Problem.Type == federationproblem.DestinationNotFoundError.Type:
		return disposition{fail: true, reason: "destination principal not found"}
	case delivery.Problem.Type == federationproblem.EventOriginMismatchError.Type:
		return disposition{fail: true, reason: "event origin refused at destination"}
	default:
		return disposition{reason: "relay answered " + delivery.Problem.Type}
	}
}

// completeDelivered moves the delivered events to the history, in one
// statement for each sender number.
//
//vetchium:multiple-commits commits the outcomes of each sender number
func (d *Deliverer) completeDelivered(
	ctx context.Context, claims []claimedEvent, indexes []int,
	settled []disposition, leaseToken pgtype.UUID,
) error {
	var failures []error
	for number, group := range byNumber(claims, indexes) {
		params := sqlc.CompleteFederationOutboxEventsParams{
			CountryShardID: number, LeaseToken: leaseToken,
		}
		for _, i := range group {
			params.EventIds = append(params.EventIds, claims[i].row.EventID)
			params.Outcomes = append(params.Outcomes, string(settled[i].outcome))
		}
		moved, err := shardtx.Statement(ctx, d.config.Pool, number,
			func(q *sqlc.Queries) (int64, error) {
				return q.CompleteFederationOutboxEvents(ctx, params)
			})
		if err != nil {
			failures = append(failures, fmt.Errorf(
				"complete federation events: %w", err))
			continue
		}
		if moved != int64(len(group)) {
			d.leaseLost(ctx, len(group)-int(moved))
		}
	}
	return errors.Join(failures...)
}

// retry schedules the next attempt of each event at indexes and logs each
// attempt; from the stalled attempt on, every failure logs at error.
//
//vetchium:multiple-commits commits the retries of each sender number
func (d *Deliverer) retry(
	ctx context.Context, claims []claimedEvent, indexes []int,
	settled []disposition, leaseToken pgtype.UUID,
) error {
	var failures []error
	for number, group := range byNumber(claims, indexes) {
		params := sqlc.RetryFederationOutboxEventsParams{
			CountryShardID: number, LeaseToken: leaseToken,
		}
		for _, i := range group {
			row := claims[i].row
			stalled := row.AttemptCount >= stalledAttempts
			level := slog.LevelWarn
			if stalled {
				level = slog.LevelError
			}
			d.config.Log.Log(ctx, level, "federation event delivery attempt failed",
				"event", "federation_event_delivery_retry",
				"eventID", dbvalue.FormatUUID(row.EventID),
				"kind", row.Kind, "attempt", row.AttemptCount,
				"stalled", stalled, "error", settled[i].reason)
			params.EventIds = append(params.EventIds, row.EventID)
			params.Reasons = append(params.Reasons, settled[i].reason)
		}
		rescheduled, err := shardtx.Statement(ctx, d.config.Pool, number,
			func(q *sqlc.Queries) (int64, error) {
				return q.RetryFederationOutboxEvents(ctx, params)
			})
		if err != nil {
			failures = append(failures, fmt.Errorf(
				"schedule federation event retries: %w", err))
			continue
		}
		if rescheduled != int64(len(group)) {
			d.leaseLost(ctx, len(group)-int(rescheduled))
		}
	}
	return errors.Join(failures...)
}

// fail stops delivering an event that no redelivery can deliver.
func (d *Deliverer) fail(
	ctx context.Context, claim claimedEvent, leaseToken pgtype.UUID, reason string,
) error {
	row := claim.row
	d.config.Log.Error("federation event undeliverable",
		"event", "federation_event_delivery_failed",
		"eventID", dbvalue.FormatUUID(row.EventID),
		"kind", row.Kind, "attempt", row.AttemptCount,
		"error", reason)
	rows, err := shardtx.Statement(ctx, d.config.Pool, row.CountryShardID,
		func(q *sqlc.Queries) (int64, error) {
			return q.FailFederationOutboxEvent(ctx,
				sqlc.FailFederationOutboxEventParams{
					LastError: reason, EventID: row.EventID,
					LeaseToken: leaseToken, TenantID: d.config.TenantID,
				})
		})
	if err != nil {
		return fmt.Errorf("fail federation event: %w", err)
	}
	if rows != 1 {
		d.leaseLost(ctx, 1)
	}
	return nil
}

// leaseLost reports rows of the batch that were deleted or claimed by
// another deliverer after their lease expired. The receiver treats a
// redelivery as a duplicate, so the rest of the batch still settles.
func (d *Deliverer) leaseLost(ctx context.Context, count int) {
	d.config.Log.WarnContext(ctx, "federation events lost their lease",
		"event", "federation_event_lease_lost", "count", count)
}
