package events

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"backend/internal/directoryclient"
	"backend/internal/shardtest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/shardtx"
)

const testKind federationspec.EventKind = "test-display-name-projected"

// integrationPools returns the owner pool, for fixtures and cleanup, and a
// pool acting as the application role, so the audit_required trigger
// applies to everything the code under test commits.
func integrationPools(t *testing.T) (*pgxpool.Pool, *pgxpool.Pool) {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	owner := shardtest.OwnerPool(t, databaseURL)
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE vetchium_app")
		return err
	}
	app, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	return owner, app
}

// seedHubUser creates the destination Hub user and removes it with every
// outbox, inbox, watermark, and audit row naming it afterwards.
func seedHubUser(t *testing.T, owner *pgxpool.Pool) Principal {
	t.Helper()
	return seedHubUserIn(t, owner, shardtest.Sender)
}

// seedHubUserIn is seedHubUser for a user of the country_shard number.
func seedHubUserIn(t *testing.T, owner *pgxpool.Pool, number int32) Principal {
	t.Helper()
	ctx := context.Background()
	did, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	text := dbvalue.FormatUUID(did)
	raw := hex.EncodeToString(did.Bytes[10:])
	_, err = owner.Exec(ctx, `INSERT INTO vetchium.hub_users
        (hub_user_did, handle, email_address, email_digest, display_name,
         password_hash, resident_country, hub_plan_oid, country_shard_id)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Before',
                'test-hash', 'SG', 'hub-free-tier', $4)`,
		did, raw[:8]+"-"+raw[:11], "events-"+text+"@example.com", number)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE entity_id = $1 OR entity_id IN (
                SELECT event_id::text FROM vetchium.federation_outbox
                WHERE destination_principal_did = $2
                UNION
                SELECT event_id::text FROM vetchium.federation_outbox_history
                WHERE destination_principal_did = $2
                UNION
                SELECT event_id::text FROM vetchium.federation_inbox
                WHERE aggregate_id = $1)`, text, did)
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.federation_outbox
            WHERE destination_principal_did = $1`, did)
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.federation_outbox_history
            WHERE destination_principal_did = $1`, did)
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.federation_inbox
            WHERE aggregate_id = $1`, text)
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.federation_event_watermarks
            WHERE destination_principal_did = $1`, did)
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.hub_users
            WHERE hub_user_did = $1`, did)
	})
	return Principal{Type: directoryspec.PrincipalHubUser, DID: did}
}

type namePayload struct {
	DisplayName string `json:"display_name"`
	Fail        bool   `json:"fail,omitempty"`
}

// projectName is an event kind registered only in tests: it projects a
// display name onto the destination Hub user, or fails once on request.
func projectName(calls *atomic.Int32, failures *atomic.Int32) Handler {
	return func(ctx context.Context, tx pgx.Tx, event Event) error {
		calls.Add(1)
		var payload namePayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE vetchium.hub_users
            SET display_name = $2 WHERE hub_user_did = $1`,
			event.Destination.DID, payload.DisplayName); err != nil {
			return err
		}
		if payload.Fail && failures.Add(-1) >= 0 {
			return errors.New("projection store unavailable")
		}
		return nil
	}
}

// fixedLocator homes every principal, or none. A homed one has usa1's number.
type fixedLocator bool

func (l fixedLocator) CountryShard(
	context.Context, *sqlc.Queries, Principal,
) (int32, error) {
	if l {
		return remoteNumber, nil
	}
	return 0, nil
}

// remoteNumber is the number of the accounts that a test receives at usa1.
const remoteNumber int32 = 102

// numberOf is the number of the accounts that a test's directory homes at a
// tenant; harness.receiver's table gives it that tenant.
var numberOf = map[string]directoryspec.CountryShardID{
	"sgp": 101, "usa1": 102, "deu": 103,
}

// directoryStub homes principals by DID; an unknown one is not found.
type directoryStub struct {
	mu    sync.Mutex
	homes map[string]string
	err   error
	calls int
}

func (d *directoryStub) ResolvePrincipal(
	_ context.Context, request directoryspec.ResolvePrincipalRequest,
) (directoryclient.PrincipalRoute, *problem.Details, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls++
	if d.err != nil {
		return directoryclient.PrincipalRoute{}, nil, d.err
	}
	home, ok := d.homes[string(request.PrincipalDID)]
	if !ok {
		details := coordinatorproblem.DirectoryEntryNotFoundError
		return directoryclient.PrincipalRoute{}, &details, nil
	}
	return directoryclient.PrincipalRoute{
		ResolvePrincipalResponse: directoryspec.ResolvePrincipalResponse{
			CountryShardID: numberOf[home],
		},
		HomeTenantID: directoryspec.TenantID(home),
	}, nil, nil
}

func (d *directoryStub) home(principal Principal, tenant string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.homes[dbvalue.FormatUUID(principal.DID)] = tenant
}

// scriptedRelay answers each request in order with responses, then with
// fallback. An answer's error leaves the whole batch unconfirmed.
type scriptedRelay struct {
	mu        sync.Mutex
	responses []func(federationspec.RelayEventRequest) (Delivery, error)
	fallback  func(federationspec.RelayEventRequest) (Delivery, error)
	requests  []federationspec.RelayEventRequest
	batches   [][]federationspec.EventID
}

func (r *scriptedRelay) DeliverBatch(
	_ context.Context, requests []federationspec.RelayEventRequest,
) ([]Delivery, error) {
	r.mu.Lock()
	first := len(r.requests)
	r.requests = append(r.requests, requests...)
	ids := make([]federationspec.EventID, len(requests))
	for i, request := range requests {
		ids[i] = request.EventID
	}
	r.batches = append(r.batches, ids)
	r.mu.Unlock()
	deliveries := make([]Delivery, len(requests))
	for i, request := range requests {
		respond := r.fallback
		if first+i < len(r.responses) {
			respond = r.responses[first+i]
		}
		if respond == nil {
			return nil, errors.New("unscripted relay call")
		}
		delivery, err := respond(request)
		if err != nil {
			return nil, err
		}
		deliveries[i] = delivery
	}
	return deliveries, nil
}

func (r *scriptedRelay) sent(eventID pgtype.UUID) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, request := range r.requests {
		if request.EventID == federationspec.EventID(dbvalue.FormatUUID(eventID)) {
			count++
		}
	}
	return count
}

// batchOf returns the index of the relay call that carried eventID, or -1.
func (r *scriptedRelay) batchOf(eventID pgtype.UUID) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, batch := range r.batches {
		if slices.Contains(batch, federationspec.EventID(dbvalue.FormatUUID(eventID))) {
			return i
		}
	}
	return -1
}

// addressed is what mesh-api makes of a relayed event: the same event with its
// destination number, which for a relayed account of these tests is usa1's.
func addressed(
	request federationspec.RelayEventRequest,
) federationspec.DeliverEventRequest {
	number := directoryspec.CountryShardID(remoteNumber)
	if request.DestinationCountryShardID != nil {
		number = *request.DestinationCountryShardID
	}
	return federationspec.DeliverEventRequest{
		EventEnvelope:             request.EventEnvelope,
		DestinationCountryShardID: number,
	}
}

// peerRelay delivers through the wire representation to a receiver that
// stands for the destination tenant, as mesh-api and the peer would.
func peerRelay(t *testing.T, receiver *Receiver, source string) func(
	federationspec.RelayEventRequest,
) (Delivery, error) {
	return func(request federationspec.RelayEventRequest) (Delivery, error) {
		if fields := request.Validate(); len(fields) != 0 {
			t.Errorf("relayed an invalid event: %v", fields)
		}
		delivered := addressed(request)
		if fields := delivered.Validate(); len(fields) != 0 {
			t.Errorf("addressed an invalid event: %v", fields)
		}
		event, err := FromWire(delivered, source)
		if err != nil {
			return Delivery{}, err
		}
		outcome, err := receiver.Receive(context.Background(), event)
		if errors.Is(err, ErrEventConflict) {
			details := federationproblem.EventConflictError
			return Delivery{Problem: &details}, nil
		}
		if errors.Is(err, ErrOriginMismatch) {
			details := federationproblem.EventOriginMismatchError
			return Delivery{Problem: &details}, nil
		}
		if err != nil {
			return Delivery{}, err
		}
		return Delivery{Outcome: outcome}, nil
	}
}

// answering is a relay response that is a definite problem.
func answering(details problem.Details) func(
	federationspec.RelayEventRequest,
) (Delivery, error) {
	return func(federationspec.RelayEventRequest) (Delivery, error) {
		return Delivery{Problem: &details}, nil
	}
}

type harness struct {
	t        *testing.T
	owner    *pgxpool.Pool
	app      *pgxpool.Pool
	user     Principal
	calls    atomic.Int32
	failures atomic.Int32
	registry *Registry
	// origin is what the test kind reports on: the destination user unless
	// a test names another principal. The directory homes it at sgp.
	origin    Principal
	directory *directoryStub
}

func newHarness(t *testing.T) *harness {
	owner, app := integrationPools(t)
	h := &harness{t: t, owner: owner, app: app, user: seedHubUser(t, owner)}
	h.origin = h.user
	h.directory = &directoryStub{homes: map[string]string{}}
	h.directory.home(h.user, "sgp")
	h.registry = NewRegistry()
	h.registry.Register(testKind, projectName(&h.calls, &h.failures),
		func(Event) (Principal, bool) { return h.origin, true })
	return h
}

// newRemoteHarness is newHarness for events that usa1 applies: the
// destination has a number that usa1 holds, and the origin, another user,
// stays at sgp.
func newRemoteHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.user = seedHubUserIn(t, h.owner, remoteNumber)
	return h
}

func (h *harness) receiver(tenant string, locator Locator) *Receiver {
	return NewReceiver(ReceiverConfig{
		Pool: h.app, TenantID: tenant, Source: "workers",
		Registry: h.registry, Locator: locator, Directory: h.directory,
		// 2 and 3 are further numbers of sgp that tests give accounts.
		Shards: shardtest.Holders{
			2: "sgp", 3: "sgp", 101: "sgp", 102: "usa1", 103: "deu",
		},
	})
}

func (h *harness) deliverer(receiver *Receiver, relay Relay, log *slog.Logger) *Deliverer {
	return NewDeliverer(DelivererConfig{
		Pool: h.app, TenantID: "sgp", Receiver: receiver, Relay: relay,
		Log: log,
	})
}

// enqueue commits an event beside an audited change, as a write
// transaction would.
func (h *harness) enqueue(version int64, payload namePayload) pgtype.UUID {
	h.t.Helper()
	return h.enqueueFor(h.user, h.aggregateID(), version, payload)
}

// enqueueFor commits one event for destination and aggregateID.
func (h *harness) enqueueFor(
	destination Principal, aggregateID string, version int64, payload namePayload,
) pgtype.UUID {
	h.t.Helper()
	return h.enqueueFrom(
		shardtest.Sender, destination, aggregateID, version, payload,
	)
}

// enqueueFrom is enqueueFor for a sending account of the country_shard
// number.
func (h *harness) enqueueFrom(
	number int32, destination Principal, aggregateID string, version int64,
	payload namePayload,
) pgtype.UUID {
	h.t.Helper()
	ctx := context.Background()
	tx, err := shardtx.Begin(ctx, h.app, number)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO vetchium.audit_events (
            tenant_id, action, entity_type, entity_id, actor_type, source
        ) VALUES ('sgp', 'test.aggregate.changed', 'hub_user', $1, 'worker',
            'workers')`, aggregateID); err != nil {
		h.t.Fatal(err)
	}
	eventID, err := Enqueue(ctx, sqlc.New(tx), Outgoing{
		Kind: testKind, Destination: destination, AggregateType: "test_aggregate",
		AggregateID: aggregateID, AggregateVersion: version,
		Payload: payload,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		h.t.Fatal(err)
	}
	return eventID
}

func (h *harness) aggregateID() string { return dbvalue.FormatUUID(h.user.DID) }

type outboxState struct {
	delivered bool
	failed    bool
	attempts  int
	lastError string
	due       bool
}

// outbox reports an event's row, or, once it left the outbox, its history.
func (h *harness) outbox(eventID pgtype.UUID) outboxState {
	h.t.Helper()
	var state outboxState
	var lastError pgtype.Text
	err := h.owner.QueryRow(context.Background(), `SELECT
            failed_at IS NOT NULL, attempt_count, last_error,
            next_attempt_at <= now()
        FROM vetchium.federation_outbox WHERE event_id = $1`, eventID).Scan(
		&state.failed, &state.attempts, &lastError, &state.due,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		state.delivered = true
		err = h.owner.QueryRow(context.Background(), `SELECT attempt_count
            FROM vetchium.federation_outbox_history WHERE event_id = $1`,
			eventID).Scan(&state.attempts)
	}
	if err != nil {
		h.t.Fatal(err)
	}
	state.lastError = lastError.String
	return state
}

// deliver makes eventID due and runs d until it is no longer pending. The
// stack's own workers share the database and may claim it first; without
// a handler for the test kind they only reschedule it.
func (h *harness) deliver(d *Deliverer, eventID pgtype.UUID) outboxState {
	h.t.Helper()
	for range 20 {
		h.makeDue(eventID)
		if _, err := d.Deliver(context.Background()); err != nil {
			h.t.Log(err)
		}
		state := h.outbox(eventID)
		if state.delivered || state.failed {
			return state
		}
	}
	return h.outbox(eventID)
}

func (h *harness) makeDue(eventID pgtype.UUID) {
	h.t.Helper()
	if _, err := h.owner.Exec(context.Background(), `UPDATE vetchium.federation_outbox
        SET next_attempt_at = now() - interval '1 second',
            lease_token = NULL, leased_until = NULL
        WHERE event_id = $1 AND failed_at IS NULL`,
		eventID); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) displayName() string {
	h.t.Helper()
	var name string
	if err := h.owner.QueryRow(context.Background(), `SELECT display_name
        FROM vetchium.hub_users WHERE hub_user_did = $1`, h.user.DID).
		Scan(&name); err != nil {
		h.t.Fatal(err)
	}
	return name
}

func (h *harness) count(sql string, args ...any) int {
	h.t.Helper()
	var count int
	if err := h.owner.QueryRow(context.Background(), sql, args...).
		Scan(&count); err != nil {
		h.t.Fatal(err)
	}
	return count
}

func (h *harness) auditCount(action string, eventID pgtype.UUID) int {
	return h.count(`SELECT count(*) FROM vetchium.audit_events
        WHERE action = $1 AND entity_id = $2`, action,
		dbvalue.FormatUUID(eventID))
}

// deliveryMechanicsAudits counts the audit events delivery no longer writes:
// claim, delivery, and retry (D7).
func (h *harness) deliveryMechanicsAudits(eventID pgtype.UUID) int {
	return h.count(`SELECT count(*) FROM vetchium.audit_events
        WHERE entity_id = $1 AND action IN (
            'federation.event.delivery-claimed', 'federation.event.delivered',
            'federation.event.retry-scheduled')`, dbvalue.FormatUUID(eventID))
}

func failingRelay(t *testing.T) *scriptedRelay {
	return &scriptedRelay{fallback: func(
		request federationspec.RelayEventRequest,
	) (Delivery, error) {
		t.Errorf("a local event went to the relay: %+v", request)
		return Delivery{}, errors.New("unexpected relay call")
	}}
}

func TestOutboxEventIDsAreVersion7(t *testing.T) {
	h := newHarness(t)
	eventID := h.enqueue(1, namePayload{DisplayName: "V7"})
	if version := eventID.Bytes[6] >> 4; version != 7 {
		t.Fatalf("event id version = %d, want 7", version)
	}
}

func TestLocalEventAppliesInProcess(t *testing.T) {
	h := newHarness(t)
	relay := failingRelay(t)
	d := h.deliverer(h.receiver("sgp", nil), relay, nil)
	eventID := h.enqueue(1, namePayload{DisplayName: "Local"})

	state := h.deliver(d, eventID)
	if !state.delivered || h.displayName() != "Local" || h.calls.Load() != 1 {
		t.Fatalf("state = %+v, name = %q, calls = %d", state, h.displayName(),
			h.calls.Load())
	}
	if count := h.count(`SELECT count(*) FROM vetchium.federation_inbox
        WHERE event_id = $1 AND source_country_shard_id = 101 AND applied
          AND aggregate_version = 1`, eventID); count != 1 {
		t.Fatalf("inbox receipts = %d", count)
	}
	if h.auditCount("federation.event.received", eventID) != 1 {
		t.Fatal("the receipt is missing its audit event")
	}
	if h.deliveryMechanicsAudits(eventID) != 0 {
		t.Fatal("delivery mechanics wrote audit events")
	}
	if count := h.count(`SELECT count(*) FROM vetchium.federation_outbox_history
        WHERE event_id = $1 AND kind = $2 AND outcome = 'applied'
          AND attempt_count = 1 AND destination_principal_did = $3
          AND aggregate_version = 1 AND delivered_at >= enqueued_at`,
		eventID, string(testKind), h.user.DID); count != 1 {
		t.Fatalf("history rows = %d", count)
	}
}

// A batch whose local applies spent a third of the lease stops applying and
// leaves the rest untouched for a later claim, so the relay call and the
// settling commits still fit in the lease.
func TestLocalAppliesStopOnceTheBatchSpentItsShareOfTheLease(t *testing.T) {
	h := newHarness(t)
	d := NewDeliverer(DelivererConfig{
		Pool: h.app, TenantID: "sgp", Receiver: h.receiver("sgp", nil),
		Relay: failingRelay(t), LeaseTTL: time.Minute,
		// Each applied event moves the clock 25 s, beyond a third of the lease.
		Now: func() time.Time {
			return time.Now().Add(time.Duration(h.calls.Load()) * 25 * time.Second)
		},
	})
	first := h.enqueueFor(h.user, h.aggregateID(), 1, namePayload{DisplayName: "One"})
	second := h.enqueueFor(h.user, h.aggregateID()+"-two", 1, namePayload{DisplayName: "Two"})
	for _, id := range []pgtype.UUID{first, second} {
		h.makeDue(id)
	}

	if _, err := d.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	applied, left := h.outbox(first), h.outbox(second)
	if !applied.delivered || left.delivered || left.failed || left.attempts != 1 ||
		h.calls.Load() != 1 {
		t.Fatalf("first = %+v, second = %+v, applied = %d", applied, left, h.calls.Load())
	}
}

func TestRemoteEventDeliversThroughTheRelay(t *testing.T) {
	h := newRemoteHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	relay := &scriptedRelay{fallback: peerRelay(t, remote, "sgp")}
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay, nil)
	eventID := h.enqueue(1, namePayload{DisplayName: "Remote"})

	state := h.deliver(d, eventID)
	if !state.delivered || relay.sent(eventID) < 1 ||
		h.displayName() != "Remote" || h.calls.Load() != 1 {
		t.Fatalf("state = %+v, sent = %d, name = %q", state,
			relay.sent(eventID), h.displayName())
	}
	if count := h.count(`SELECT count(*) FROM vetchium.audit_events
        WHERE action = 'federation.event.received' AND entity_id = $1
          AND tenant_id = 'usa1' AND actor_type = 'tenant'
          AND actor_id = 'sgp'`, dbvalue.FormatUUID(eventID)); count != 1 {
		t.Fatalf("receipt audit events = %d", count)
	}
}

func TestDuplicateAndConflictingEventIDs(t *testing.T) {
	h := newRemoteHarness(t)
	ctx := context.Background()
	receiver := h.receiver("usa1", fixedLocator(true))
	eventID, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	event := Event{
		EventID: eventID, SourceTenantID: "sgp", Kind: testKind,
		SourceCountryShardID: 101, DestinationCountryShardID: remoteNumber,
		Destination: h.user, AggregateType: "test_aggregate",
		AggregateID: h.aggregateID(), AggregateVersion: 1,
		Payload: json.RawMessage(`{"display_name":"First"}`),
	}
	first, err := receiver.Receive(ctx, event)
	if err != nil || first != federationspec.EventApplied {
		t.Fatalf("first = %q, %v", first, err)
	}
	reencoded := event
	reencoded.Payload = json.RawMessage(` { "display_name" : "First" }`)
	again, err := receiver.Receive(ctx, reencoded)
	if err != nil || again != federationspec.EventDuplicate || h.calls.Load() != 1 {
		t.Fatalf("duplicate = %q, %v, calls = %d", again, err, h.calls.Load())
	}
	if h.auditCount("federation.event.received", eventID) != 1 {
		t.Fatal("a duplicate added an audit event")
	}
	for name, change := range map[string]func(*Event){
		"payload": func(e *Event) {
			e.Payload = json.RawMessage(`{"display_name":"Other"}`)
		},
		"source number": func(e *Event) {
			e.SourceTenantID, e.SourceCountryShardID = "deu", 103
		},
		"version": func(e *Event) { e.AggregateVersion = 2 },
		"kind":    func(e *Event) { e.Kind = "test-other-projection" },
	} {
		changed := event
		change(&changed)
		if _, err := receiver.Receive(ctx, changed); !errors.Is(
			err, ErrEventConflict,
		) {
			t.Errorf("%s change err = %v, want conflict", name, err)
		}
	}
	if h.displayName() != "First" {
		t.Fatalf("a conflicting event applied: %q", h.displayName())
	}

	var logs bytes.Buffer
	relay := &scriptedRelay{fallback: func(
		federationspec.RelayEventRequest,
	) (Delivery, error) {
		details := federationproblem.EventConflictError
		return Delivery{Problem: &details}, nil
	}}
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay,
		slog.New(slog.NewTextHandler(&logs, nil)))
	conflicted := h.enqueue(2, namePayload{DisplayName: "Conflicted"})
	state := h.deliver(d, conflicted)
	if !state.failed || state.lastError != "event id conflict at destination" ||
		h.auditCount("federation.event.delivery-failed", conflicted) != 1 ||
		!bytes.Contains(logs.Bytes(), []byte("federation_event_delivery_failed")) {
		t.Fatalf("conflict state = %+v, logs = %s", state, logs.String())
	}
}

func TestOlderVersionsNeverOverwriteNewerState(t *testing.T) {
	h := newRemoteHarness(t)
	ctx := context.Background()
	receiver := h.receiver("usa1", fixedLocator(true))
	receive := func(version int64, name string) federationspec.EventDeliveryOutcome {
		t.Helper()
		eventID, err := dbvalue.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := receiver.Receive(ctx, Event{
			EventID: eventID, SourceTenantID: "sgp", Kind: testKind,
			SourceCountryShardID: 101, DestinationCountryShardID: remoteNumber,
			Destination: h.user, AggregateType: "test_aggregate",
			AggregateID: h.aggregateID(), AggregateVersion: version,
			Payload: json.RawMessage(fmt.Sprintf(`{"display_name":%q}`, name)),
		})
		if err != nil {
			t.Fatal(err)
		}
		return outcome
	}
	if outcome := receive(3, "Third"); outcome != federationspec.EventApplied {
		t.Fatalf("v3 = %q", outcome)
	}
	if outcome := receive(2, "Second"); outcome != federationspec.EventSuperseded {
		t.Fatalf("late v2 = %q", outcome)
	}
	if outcome := receive(3, "Third again"); outcome != federationspec.EventSuperseded {
		t.Fatalf("another v3 = %q", outcome)
	}
	if h.displayName() != "Third" || h.calls.Load() != 1 {
		t.Fatalf("name = %q, calls = %d", h.displayName(), h.calls.Load())
	}
	if outcome := receive(4, "Fourth"); outcome != federationspec.EventApplied ||
		h.displayName() != "Fourth" {
		t.Fatalf("v4 = %q, name = %q", outcome, h.displayName())
	}
	if count := h.count(`SELECT count(*) FROM vetchium.federation_inbox
        WHERE aggregate_id = $1 AND NOT applied`, h.aggregateID()); count != 2 {
		t.Fatalf("superseded receipts = %d, want 2", count)
	}
}

func TestDeliveryRetriesAfterTheDestinationFails(t *testing.T) {
	h := newRemoteHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	relay := &scriptedRelay{
		responses: []func(federationspec.RelayEventRequest) (Delivery, error){
			func(federationspec.RelayEventRequest) (Delivery, error) {
				return Delivery{}, errors.New("federation event relay " +
					federationproblem.EventUndeliveredError.Type)
			},
		},
		fallback: peerRelay(t, remote, "sgp"),
	}
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay, nil)
	eventID := h.enqueue(1, namePayload{DisplayName: "Eventually"})
	h.makeDue(eventID)
	if _, err := d.Deliver(context.Background()); err != nil {
		t.Log(err)
	}
	state := h.outbox(eventID)
	if relay.sent(eventID) == 1 && (state.delivered || state.due ||
		state.attempts < 1 || state.lastError == "" ||
		h.deliveryMechanicsAudits(eventID) != 0) {
		t.Fatalf("after failed attempt = %+v", state)
	}
	state = h.deliver(d, eventID)
	if !state.delivered || h.displayName() != "Eventually" {
		t.Fatalf("after retry = %+v, name = %q", state, h.displayName())
	}

	// A failing local handler rolls back its receipt and watermark too.
	h.user = h.origin
	h.failures.Store(1)
	local := h.deliverer(h.receiver("sgp", nil), failingRelay(t), nil)
	failing := h.enqueue(2, namePayload{DisplayName: "Recovered", Fail: true})
	h.makeDue(failing)
	if _, err := local.Deliver(context.Background()); err != nil {
		t.Log(err)
	}
	if h.failures.Load() == 0 {
		if state := h.outbox(failing); state.delivered ||
			h.displayName() != "Before" ||
			h.count(`SELECT count(*) FROM vetchium.federation_inbox
                WHERE event_id = $1`, failing) != 0 {
			t.Fatalf("failed handler committed: %+v", state)
		}
	}
	if state := h.deliver(local, failing); !state.delivered ||
		h.displayName() != "Recovered" {
		t.Fatalf("after handler recovery = %+v, name = %q", state,
			h.displayName())
	}
}

func TestExpiredLeaseIsClaimedAgain(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	d := h.deliverer(h.receiver("sgp", nil), failingRelay(t), nil)
	eventID := h.enqueue(1, namePayload{DisplayName: "Leased"})
	staleLease, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	// A worker that claimed the event and stopped before finishing.
	if _, err := h.owner.Exec(ctx, `UPDATE vetchium.federation_outbox
        SET lease_token = $2, leased_until = now() + interval '1 hour',
            next_attempt_at = now() - interval '1 second',
            attempt_count = attempt_count + 1
        WHERE event_id = $1`, eventID, staleLease); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Deliver(ctx); err != nil {
		t.Log(err)
	}
	if state := h.outbox(eventID); state.delivered {
		t.Fatal("a leased event was delivered")
	}
	// Another worker's lease token completes nothing.
	otherLease, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	moved, err := sqlc.New(h.app).CompleteFederationOutboxEvents(ctx,
		sqlc.CompleteFederationOutboxEventsParams{
			CountryShardID: shardtest.Sender,
			EventIds:       []pgtype.UUID{eventID}, Outcomes: []string{"applied"},
			LeaseToken: otherLease,
		})
	if err != nil || moved != 0 || h.outbox(eventID).delivered {
		t.Fatalf("completion with another lease = %d, %v", moved, err)
	}
	if _, err := h.owner.Exec(ctx, `UPDATE vetchium.federation_outbox
        SET leased_until = now() - interval '1 second'
        WHERE event_id = $1`, eventID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Deliver(ctx); err != nil {
		t.Log(err)
	}
	state := h.outbox(eventID)
	if !state.delivered {
		state = h.deliver(d, eventID)
	}
	if !state.delivered || h.displayName() != "Leased" {
		t.Fatalf("after lease expiry = %+v", state)
	}
}

func TestUnknownDestinationFailsTheEvent(t *testing.T) {
	h := newHarness(t)
	relay := &scriptedRelay{fallback: func(
		federationspec.RelayEventRequest,
	) (Delivery, error) {
		details := federationproblem.DestinationNotFoundError
		return Delivery{Problem: &details}, nil
	}}
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	eventID := h.enqueue(1, namePayload{DisplayName: "Nobody"})
	state := h.deliver(d, eventID)
	if !state.failed || state.lastError != "destination principal not found" ||
		h.displayName() != "Before" {
		t.Fatalf("state = %+v", state)
	}
}

// An event older than the delivery age limit fails with an audit event and
// is never sent; a younger one is retried (D8).
func TestEventOlderThanTheAgeLimitFailsAndYoungerOnesRetry(t *testing.T) {
	h := newHarness(t)
	relay := &scriptedRelay{fallback: func(
		federationspec.RelayEventRequest,
	) (Delivery, error) {
		return Delivery{}, errors.New("destination unreachable")
	}}
	d := NewDeliverer(DelivererConfig{
		Pool: h.app, TenantID: "sgp", MaxAge: 24 * time.Hour,
		Receiver: h.receiver("sgp", fixedLocator(false)), Relay: relay,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	age := func(eventID pgtype.UUID, interval string) {
		if _, err := h.owner.Exec(context.Background(),
			`UPDATE vetchium.federation_outbox
            SET created_at = now() - $2::interval WHERE event_id = $1`,
			eventID, interval); err != nil {
			h.t.Fatal(err)
		}
	}

	young := h.enqueue(1, namePayload{DisplayName: "Young"})
	age(young, "23 hours")
	old := h.enqueue(2, namePayload{DisplayName: "Old"})
	age(old, "90 days")
	for _, eventID := range []pgtype.UUID{young, old} {
		h.makeDue(eventID)
	}
	state := h.deliver(d, old)
	if !state.failed || !strings.Contains(state.lastError, "delivery age limit") ||
		relay.sent(old) != 0 ||
		h.auditCount("federation.event.delivery-failed", old) != 1 {
		t.Fatalf("old event: %+v, sent %d, failed audits %d", state,
			relay.sent(old), h.auditCount("federation.event.delivery-failed", old))
	}
	// A stack worker may have claimed the young event first; either way it
	// is still pending with an attempt recorded.
	if state := h.outbox(young); state.failed || state.delivered ||
		h.auditCount("federation.event.delivery-failed", young) != 0 {
		t.Fatalf("young event: %+v", state)
	}
}

func TestRemoteEventFromATenantNotHomingItsOriginIsRefused(t *testing.T) {
	h := newHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	relay := &scriptedRelay{fallback: peerRelay(t, remote, "sgp")}
	var logs bytes.Buffer
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay,
		slog.New(slog.NewTextHandler(&logs, nil)))

	// The directory homes the origin elsewhere, then not at all.
	for name, arrange := range map[string]func(){
		"homed elsewhere": func() { h.directory.home(h.origin, "deu") },
		"unknown": func() {
			h.origin = Principal{
				Type: directoryspec.PrincipalOrg, DID: h.user.DID,
			}
			h.origin.DID.Bytes[0] ^= 0xff
		},
	} {
		arrange()
		eventID := h.enqueue(1, namePayload{DisplayName: "Forged"})
		state := h.deliver(d, eventID)
		if !state.failed ||
			state.lastError != "event origin refused at destination" {
			t.Fatalf("%s: state = %+v", name, state)
		}
		if h.displayName() != "Before" || h.calls.Load() != 0 ||
			h.count(`SELECT count(*) FROM vetchium.federation_inbox
                WHERE event_id = $1`, eventID) != 0 ||
			h.count(`SELECT count(*) FROM vetchium.federation_event_watermarks
                WHERE destination_principal_did = $1`, h.user.DID) != 0 {
			t.Fatalf("%s: a refused event left effects", name)
		}
	}
}

func TestOriginLookupFailureIsRetried(t *testing.T) {
	h := newHarness(t)
	h.directory.err = errors.New("coordinator unreachable")
	remote := h.receiver("usa1", fixedLocator(true))
	eventID, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	_, err = remote.Receive(context.Background(), Event{
		EventID: eventID, SourceTenantID: "sgp", Kind: testKind,
		SourceCountryShardID: 101, DestinationCountryShardID: remoteNumber,
		Destination: h.user, AggregateType: "test_aggregate",
		AggregateID: h.aggregateID(), AggregateVersion: 1,
		Payload: json.RawMessage(`{"display_name":"Later"}`),
	})
	if err == nil || errors.Is(err, ErrOriginMismatch) {
		t.Fatalf("err = %v, want a retryable error", err)
	}
	if h.displayName() != "Before" || h.count(`SELECT count(*)
        FROM vetchium.federation_inbox WHERE event_id = $1`, eventID) != 0 {
		t.Fatal("an unverified event applied")
	}
}

func TestLocalEventWhoseOriginIsNotLocalFails(t *testing.T) {
	h := newHarness(t)
	h.origin = Principal{Type: directoryspec.PrincipalOrg, DID: h.user.DID}
	h.origin.DID.Bytes[0] ^= 0xff
	d := h.deliverer(h.receiver("sgp", nil), failingRelay(t),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	eventID := h.enqueue(1, namePayload{DisplayName: "Local forgery"})
	state := h.deliver(d, eventID)
	if !state.failed || state.lastError != "event origin not homed here" ||
		h.displayName() != "Before" || h.calls.Load() != 0 ||
		h.directory.calls != 0 {
		t.Fatalf("state = %+v, directory calls = %d", state, h.directory.calls)
	}
}

// principalLocator homes only the listed principals.
type principalLocator map[Principal]bool

func (l principalLocator) CountryShard(
	_ context.Context, _ *sqlc.Queries, principal Principal,
) (int32, error) {
	if l[principal] {
		return shardtest.Sender, nil
	}
	return 0, nil
}

// historyOutcome returns the outcome recorded for a delivered event.
func (h *harness) historyOutcome(eventID pgtype.UUID) string {
	h.t.Helper()
	var outcome string
	if err := h.owner.QueryRow(context.Background(), `SELECT outcome
        FROM vetchium.federation_outbox_history WHERE event_id = $1`, eventID).
		Scan(&outcome); err != nil {
		h.t.Fatal(err)
	}
	return outcome
}

// deliverUntilSettled runs d until every event left the outbox or failed. The
// stack's own workers may claim a row first, so it makes them due again.
func (h *harness) deliverUntilSettled(d *Deliverer, eventIDs ...pgtype.UUID) {
	h.t.Helper()
	for range 20 {
		pending := false
		for _, eventID := range eventIDs {
			if state := h.outbox(eventID); !state.delivered && !state.failed {
				pending = true
				h.makeDue(eventID)
			}
		}
		if !pending {
			return
		}
		if _, err := d.Deliver(context.Background()); err != nil {
			h.t.Log(err)
		}
	}
}

func TestMixedLocalAndRemoteBatchCompletes(t *testing.T) {
	h := newHarness(t)
	remoteUser := seedHubUserIn(t, h.owner, remoteNumber)
	h.directory.home(remoteUser, "usa1")
	remote := h.receiver("usa1", fixedLocator(true))
	relay := &scriptedRelay{fallback: peerRelay(t, remote, "sgp")}
	// h.user is the origin of every event and homed here; remoteUser is not.
	locator := principalLocator{h.user: true}
	d := h.deliverer(h.receiver("sgp", locator), relay, nil)

	var local, remoteEvents []pgtype.UUID
	for i := range 3 {
		aggregate := fmt.Sprintf("local-%d-%s", i, h.aggregateID())
		local = append(local, h.enqueueFor(h.user, aggregate, 1,
			namePayload{DisplayName: "Local"}))
		aggregate = fmt.Sprintf("remote-%d-%s", i, dbvalue.FormatUUID(remoteUser.DID))
		remoteEvents = append(remoteEvents, h.enqueueFor(remoteUser, aggregate, 1,
			namePayload{DisplayName: "Remote"}))
	}
	all := append(slices.Clone(local), remoteEvents...)
	h.deliverUntilSettled(d, all...)

	for _, eventID := range all {
		state := h.outbox(eventID)
		if !state.delivered || h.historyOutcome(eventID) != "applied" ||
			h.deliveryMechanicsAudits(eventID) != 0 ||
			h.auditCount("federation.event.received", eventID) != 1 {
			t.Fatalf("event %s: state = %+v", dbvalue.FormatUUID(eventID), state)
		}
		if count := h.count(`SELECT count(*) FROM vetchium.federation_outbox
            WHERE event_id = $1`, eventID); count != 0 {
			t.Fatalf("a delivered event stayed in the outbox")
		}
	}
	// Local events never reach the relay; the remote ones share one call.
	batch := relay.batchOf(remoteEvents[0])
	for _, eventID := range local {
		if relay.sent(eventID) != 0 {
			t.Fatal("a local event went to the relay")
		}
	}
	for _, eventID := range remoteEvents {
		if relay.sent(eventID) != 1 || relay.batchOf(eventID) != batch {
			t.Fatalf("remote events were not sent once in one call: %v", relay.batches)
		}
	}
	if count := h.count(`SELECT count(*) FROM vetchium.audit_events
        WHERE action = 'federation.event.received' AND tenant_id = 'usa1'
          AND entity_id = ANY($1)`, eventIDTexts(remoteEvents)); count != 3 {
		t.Fatalf("remote receipt audit events = %d", count)
	}
}

func eventIDTexts(ids []pgtype.UUID) []string {
	texts := make([]string, len(ids))
	for i, id := range ids {
		texts[i] = dbvalue.FormatUUID(id)
	}
	return texts
}

func TestOneRemoteFailureRetriesOnlyThatEvent(t *testing.T) {
	h := newRemoteHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	peer := peerRelay(t, remote, "sgp")
	var slow pgtype.UUID
	relay := &scriptedRelay{fallback: func(
		request federationspec.RelayEventRequest,
	) (Delivery, error) {
		if request.EventID == federationspec.EventID(dbvalue.FormatUUID(slow)) {
			return answering(federationproblem.EventUndeliveredError)(request)
		}
		return peer(request)
	}}
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay, nil)
	first := h.enqueueFor(h.user, "retry-a-"+h.aggregateID(), 1, namePayload{DisplayName: "A"})
	slow = h.enqueueFor(h.user, "retry-b-"+h.aggregateID(), 1, namePayload{DisplayName: "B"})
	third := h.enqueueFor(h.user, "retry-c-"+h.aggregateID(), 1, namePayload{DisplayName: "C"})
	for _, eventID := range []pgtype.UUID{first, slow, third} {
		h.makeDue(eventID)
	}
	if _, err := d.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, eventID := range []pgtype.UUID{first, third} {
		if state := h.outbox(eventID); !state.delivered {
			t.Fatalf("a healthy event waited for the failing one: %+v", state)
		}
	}
	state := h.outbox(slow)
	if state.delivered || state.failed || state.due || state.attempts != 1 ||
		!strings.Contains(state.lastError, "federation-event-undelivered") ||
		h.deliveryMechanicsAudits(slow) != 0 {
		t.Fatalf("failing event = %+v", state)
	}
	// Its retry is a lease-free row due later, with the backoff of its attempt.
	if count := h.count(`SELECT count(*) FROM vetchium.federation_outbox
        WHERE event_id = $1 AND lease_token IS NULL
          AND next_attempt_at > now() AND next_attempt_at <= now() + interval '5 seconds'`,
		slow); count != 1 {
		t.Fatal("the failing event was not scheduled for retry")
	}
}

func TestConflictFailsOnlyThatEvent(t *testing.T) {
	h := newRemoteHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	peer := peerRelay(t, remote, "sgp")
	var conflicted pgtype.UUID
	relay := &scriptedRelay{fallback: func(
		request federationspec.RelayEventRequest,
	) (Delivery, error) {
		if request.EventID == federationspec.EventID(dbvalue.FormatUUID(conflicted)) {
			return answering(federationproblem.EventConflictError)(request)
		}
		return peer(request)
	}}
	var logs bytes.Buffer
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay,
		slog.New(slog.NewTextHandler(&logs, nil)))
	first := h.enqueueFor(h.user, "conflict-a-"+h.aggregateID(), 1, namePayload{DisplayName: "A"})
	conflicted = h.enqueueFor(h.user, "conflict-b-"+h.aggregateID(), 1, namePayload{DisplayName: "B"})
	third := h.enqueueFor(h.user, "conflict-c-"+h.aggregateID(), 1, namePayload{DisplayName: "C"})
	for _, eventID := range []pgtype.UUID{first, conflicted, third} {
		h.makeDue(eventID)
	}
	if _, err := d.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, eventID := range []pgtype.UUID{first, third} {
		if state := h.outbox(eventID); !state.delivered {
			t.Fatalf("a healthy event was not delivered: %+v", state)
		}
	}
	state := h.outbox(conflicted)
	if !state.failed || state.lastError != "event id conflict at destination" ||
		h.auditCount("federation.event.delivery-failed", conflicted) != 1 ||
		h.deliveryMechanicsAudits(conflicted) != 0 ||
		!bytes.Contains(logs.Bytes(), []byte("federation_event_delivery_failed")) {
		t.Fatalf("conflicted event = %+v", state)
	}
	// A failed row stays for an operator and is never claimed again.
	h.makeDue(conflicted)
	if _, err := d.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	if relay.sent(conflicted) != 1 {
		t.Fatal("a failed event was delivered again")
	}
}

func TestFailingLocalEventDoesNotBlockTheBatch(t *testing.T) {
	h := newHarness(t)
	h.failures.Store(1)
	d := h.deliverer(h.receiver("sgp", nil), failingRelay(t), nil)
	failing := h.enqueueFor(h.user, "local-fail-"+h.aggregateID(), 1,
		namePayload{DisplayName: "Fails", Fail: true})
	healthy := h.enqueueFor(h.user, "local-ok-"+h.aggregateID(), 1,
		namePayload{DisplayName: "Healthy"})
	h.makeDue(failing)
	h.makeDue(healthy)
	if _, err := d.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	if state := h.outbox(healthy); !state.delivered {
		t.Fatalf("healthy event = %+v", state)
	}
	state := h.outbox(failing)
	if state.delivered || state.failed || state.attempts != 1 ||
		h.count(`SELECT count(*) FROM vetchium.federation_inbox
            WHERE event_id = $1`, failing) != 0 {
		t.Fatalf("failing event = %+v", state)
	}
}

func TestEventsOfOneAggregateInOneBatchApplyInOrderOrSupersede(t *testing.T) {
	h := newRemoteHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	relay := &scriptedRelay{fallback: peerRelay(t, remote, "sgp")}
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay, nil)
	// The newer version was enqueued first, so it is sent first.
	newer := h.enqueue(2, namePayload{DisplayName: "Newer"})
	older := h.enqueue(1, namePayload{DisplayName: "Older"})
	h.deliverUntilSettled(d, newer, older)
	if h.historyOutcome(newer) != "applied" ||
		h.historyOutcome(older) != "superseded" ||
		h.displayName() != "Newer" || h.calls.Load() != 1 {
		t.Fatalf("outcomes = %s, %s; name = %q",
			h.historyOutcome(newer), h.historyOutcome(older), h.displayName())
	}
}

func TestTwoDeliverersNeverDeliverOneEventTwice(t *testing.T) {
	h := newRemoteHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	peer := peerRelay(t, remote, "sgp")
	relay := &scriptedRelay{fallback: func(
		request federationspec.RelayEventRequest,
	) (Delivery, error) {
		time.Sleep(time.Millisecond)
		return peer(request)
	}}
	locator := fixedLocator(false)
	first := h.deliverer(h.receiver("sgp", locator), relay, nil)
	second := h.deliverer(h.receiver("sgp", locator), relay, nil)

	ctx := context.Background()
	tx, err := shardtx.Begin(ctx, h.app, shardtest.Sender)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO vetchium.audit_events (
            tenant_id, action, entity_type, entity_id, actor_type, source
        ) VALUES ('sgp', 'test.aggregate.changed', 'hub_user', $1, 'worker',
            'workers')`, h.aggregateID()); err != nil {
		t.Fatal(err)
	}
	var outgoing []Outgoing
	for i := range 250 {
		outgoing = append(outgoing, Outgoing{
			Kind: testKind, Destination: h.user, AggregateType: "test_aggregate",
			AggregateID:      fmt.Sprintf("concurrent-%d-%s", i, h.aggregateID()),
			AggregateVersion: 1, Payload: namePayload{DisplayName: "Concurrent"},
		})
	}
	if err := EnqueueAll(ctx, sqlc.New(tx), outgoing); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	for _, d := range []*Deliverer{first, second} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, err := d.Deliver(ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wait.Wait()

	relay.mu.Lock()
	sent := map[federationspec.EventID]int{}
	for _, request := range relay.requests {
		sent[request.EventID]++
	}
	relay.mu.Unlock()
	var mine int
	rows, err := h.owner.Query(ctx, `SELECT event_id FROM vetchium.federation_outbox_history
        WHERE destination_principal_did = $1 AND aggregate_id LIKE 'concurrent-%'`,
		h.user.DID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var eventID pgtype.UUID
		if err := rows.Scan(&eventID); err != nil {
			t.Fatal(err)
		}
		mine++
		if count := sent[federationspec.EventID(dbvalue.FormatUUID(eventID))]; count != 1 {
			t.Fatalf("event %s was sent %d times", dbvalue.FormatUUID(eventID), count)
		}
	}
	if mine != 250 {
		t.Fatalf("delivered %d of 250 events", mine)
	}
}

func TestReceiveBatchResolvesEachOriginOnce(t *testing.T) {
	h := newRemoteHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	var received []Event
	for i := range 5 {
		eventID, err := dbvalue.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		received = append(received, Event{
			EventID: eventID, SourceTenantID: "sgp", Kind: testKind,
			SourceCountryShardID: 101, DestinationCountryShardID: remoteNumber,
			Destination: h.user, AggregateType: "test_aggregate",
			AggregateID:      fmt.Sprintf("origins-%d-%s", i, h.aggregateID()),
			AggregateVersion: 1,
			Payload:          json.RawMessage(`{"display_name":"Batch"}`),
		})
	}
	// The same id with another payload conflicts alone.
	conflicting := received[1]
	conflicting.Payload = json.RawMessage(`{"display_name":"Other"}`)
	received = append(received, conflicting)
	answers := remote.ReceiveBatch(context.Background(), received)
	for i, answer := range answers {
		switch {
		case i == 5 && !errors.Is(answer.Err, ErrEventConflict):
			t.Fatalf("conflicting event = %+v", answer)
		case i < 5 && (answer.Err != nil || answer.Outcome != federationspec.EventApplied):
			t.Fatalf("event %d = %+v", i, answer)
		}
	}
	if h.directory.calls != 1 {
		t.Fatalf("directory lookups = %d, want one for the shared origin",
			h.directory.calls)
	}
}

func TestStalledAttemptsLogAtError(t *testing.T) {
	h := newHarness(t)
	var logs bytes.Buffer
	relay := &scriptedRelay{fallback: func(
		federationspec.RelayEventRequest,
	) (Delivery, error) {
		return Delivery{}, errors.New("relay unreachable")
	}}
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay,
		slog.New(slog.NewTextHandler(&logs, nil)))
	eventID := h.enqueue(1, namePayload{DisplayName: "Stalled"})
	if _, err := h.owner.Exec(context.Background(), `UPDATE vetchium.federation_outbox
        SET attempt_count = $2 WHERE event_id = $1`, eventID,
		stalledAttempts-1); err != nil {
		t.Fatal(err)
	}
	h.makeDue(eventID)
	if _, err := d.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(logs.Bytes(), []byte("level=ERROR")) ||
		!bytes.Contains(logs.Bytes(), []byte("stalled=true")) ||
		!bytes.Contains(logs.Bytes(), []byte(dbvalue.FormatUUID(eventID))) {
		t.Fatalf("logs = %s", logs.String())
	}
}

func TestMonthlyPartitionFunctionIsIdempotentAndAllowlisted(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	q := sqlc.New(h.app)
	partitions := func() int {
		return h.count(`SELECT count(*) FROM pg_inherits
            WHERE inhparent = 'vetchium.federation_outbox_history'::regclass`)
	}
	before := partitions()
	if before < 2 {
		t.Fatalf("migration created %d partitions, want the current and next month", before)
	}
	for range 2 {
		if _, err := q.EnsureMonthlyPartitions(ctx, sqlc.EnsureMonthlyPartitionsParams{
			Parent: "vetchium.federation_outbox_history", MonthsAhead: 3,
		}); err != nil {
			t.Fatal(err)
		}
	}
	after := partitions()
	if after < before || after < 4 {
		t.Fatalf("partitions = %d, was %d", after, before)
	}
	created, err := q.EnsureMonthlyPartitions(ctx, sqlc.EnsureMonthlyPartitionsParams{
		Parent: "vetchium.federation_outbox_history", MonthsAhead: 3,
	})
	if err != nil || created != 0 || partitions() != after {
		t.Fatalf("a repeated call created %d partitions: %v", created, err)
	}
	for name, params := range map[string]sqlc.EnsureMonthlyPartitionsParams{
		"another table":  {Parent: "vetchium.hub_users", MonthsAhead: 1},
		"a partition":    {Parent: "vetchium.federation_outbox", MonthsAhead: 1},
		"too many":       {Parent: "vetchium.federation_outbox_history", MonthsAhead: 13},
		"negative range": {Parent: "vetchium.federation_outbox_history", MonthsAhead: -1},
	} {
		if _, err := q.EnsureMonthlyPartitions(ctx, params); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestARowDeletedMidBatchDoesNotStrandTheRest(t *testing.T) {
	h := newRemoteHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	peer := peerRelay(t, remote, "sgp")
	var doomed pgtype.UUID
	relay := &scriptedRelay{fallback: func(
		request federationspec.RelayEventRequest,
	) (Delivery, error) {
		if request.EventID == federationspec.EventID(dbvalue.FormatUUID(doomed)) {
			// Its row vanishes, as a cleanup would, and its answer is a
			// failure that must be recorded.
			if _, err := h.owner.Exec(context.Background(), `DELETE FROM
                vetchium.federation_outbox WHERE event_id = $1`, doomed); err != nil {
				t.Error(err)
			}
			return answering(federationproblem.EventConflictError)(request)
		}
		return peer(request)
	}}
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	doomed = h.enqueueFor(h.user, "doomed-"+h.aggregateID(), 1, namePayload{DisplayName: "A"})
	others := []pgtype.UUID{
		h.enqueueFor(h.user, "kept-a-"+h.aggregateID(), 1, namePayload{DisplayName: "B"}),
		h.enqueueFor(h.user, "kept-b-"+h.aggregateID(), 1, namePayload{DisplayName: "C"}),
	}
	h.makeDue(doomed)
	for _, eventID := range others {
		h.makeDue(eventID)
	}
	if _, err := d.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, eventID := range others {
		if state := h.outbox(eventID); !state.delivered {
			t.Fatalf("a batchmate was stranded: %+v", state)
		}
	}
}

const testShardKind federationspec.EventKind = "test-shard-announced"

// shardHarness adds a kind addressed to a country_shard to h. Its handler
// counts calls; the aggregate is a fresh ID, which the cleanup removes with
// every row that names it.
func shardHarness(t *testing.T) (*harness, *atomic.Int32, string) {
	t.Helper()
	h := newHarness(t)
	var calls atomic.Int32
	h.registry.RegisterShardDestination(testShardKind,
		func(context.Context, pgx.Tx, Event) error {
			calls.Add(1)
			return nil
		},
		func(Event) (Principal, bool) { return h.origin, true })
	aggregateID := dbvalue.FormatUUID(mustNewUUID(t))
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = h.owner.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE entity_id = $1 OR entity_id IN (
                SELECT event_id::text FROM vetchium.federation_outbox
                WHERE aggregate_id = $1
                UNION
                SELECT event_id::text FROM vetchium.federation_outbox_history
                WHERE aggregate_id = $1
                UNION
                SELECT event_id::text FROM vetchium.federation_inbox
                WHERE aggregate_id = $1)`, aggregateID)
		for _, table := range []string{
			"federation_outbox", "federation_outbox_history",
			"federation_inbox", "federation_shard_event_watermarks",
		} {
			_, _ = h.owner.Exec(ctx, `DELETE FROM vetchium.`+table+`
                WHERE aggregate_id = $1`, aggregateID)
		}
	})
	return h, &calls, aggregateID
}

func mustNewUUID(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (h *harness) enqueueShard(
	number int32, aggregateID string, version int64,
) pgtype.UUID {
	h.t.Helper()
	ctx := context.Background()
	tx, err := shardtx.Begin(ctx, h.app, shardtest.Sender)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO vetchium.audit_events (
            tenant_id, action, entity_type, entity_id, actor_type, source
        ) VALUES ('sgp', 'test.aggregate.changed', 'hub_user', $1, 'worker',
            'workers')`, aggregateID); err != nil {
		h.t.Fatal(err)
	}
	eventID, err := Enqueue(ctx, sqlc.New(tx), Outgoing{
		Kind: testShardKind, DestinationCountryShardID: number,
		AggregateType: "test_aggregate", AggregateID: aggregateID,
		AggregateVersion: version, Payload: namePayload{DisplayName: "x"},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		h.t.Fatal(err)
	}
	return eventID
}

func TestShardEventForAHeldNumberAppliesInProcessWithOneWatermark(t *testing.T) {
	h, calls, aggregateID := shardHarness(t)
	d := h.deliverer(h.receiver("sgp", nil), failingRelay(t), nil)
	first := h.enqueueShard(101, aggregateID, 1)

	state := h.deliver(d, first)
	if !state.delivered || calls.Load() != 1 {
		t.Fatalf("state = %+v, calls = %d", state, calls.Load())
	}
	if count := h.count(`SELECT count(*) FROM vetchium.federation_outbox_history
        WHERE event_id = $1 AND destination_principal_type = 'country_shard'
          AND destination_country_shard_id = 101
          AND destination_principal_did IS NULL
          AND outcome = 'applied'`, first); count != 1 {
		t.Fatalf("history rows = %d", count)
	}
	if count := h.count(`SELECT count(*) FROM vetchium.federation_shard_event_watermarks
        WHERE kind = $1 AND country_shard_id = 101 AND aggregate_id = $2
          AND aggregate_version = 1`, string(testShardKind), aggregateID); count != 1 {
		t.Fatalf("number watermarks = %d", count)
	}
	// A newer event of the aggregate applies; an older one is superseded.
	if state := h.deliver(d, h.enqueueShard(101, aggregateID, 3)); !state.delivered {
		t.Fatalf("newer event state = %+v", state)
	}
	older := h.enqueueShard(101, aggregateID, 2)
	if state := h.deliver(d, older); !state.delivered || calls.Load() != 2 {
		t.Fatalf("older event state = %+v, calls = %d", state, calls.Load())
	}
	if count := h.count(`SELECT count(*) FROM vetchium.federation_outbox_history
        WHERE event_id = $1 AND outcome = 'superseded'`, older); count != 1 {
		t.Fatal("the older event was not superseded")
	}
	if count := h.count(`SELECT count(*) FROM vetchium.federation_shard_event_watermarks
        WHERE aggregate_id = $1`, aggregateID); count != 1 {
		t.Fatalf("number watermarks = %d, want one", count)
	}
}

func TestShardEventForAnotherTenantsNumberGoesToTheRelayNamingTheNumber(t *testing.T) {
	h, calls, aggregateID := shardHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	relay := &scriptedRelay{fallback: func(
		request federationspec.RelayEventRequest,
	) (Delivery, error) {
		if request.DestinationCountryShardID == nil ||
			*request.DestinationCountryShardID != 102 ||
			request.DestinationPrincipalType != "" || request.DestinationPrincipalDID != "" {
			t.Errorf("relayed destination = %+v", request)
		}
		return peerRelay(t, remote, "sgp")(request)
	}}
	d := h.deliverer(h.receiver("sgp", fixedLocator(false)), relay, nil)
	eventID := h.enqueueShard(102, aggregateID, 1)

	state := h.deliver(d, eventID)
	if !state.delivered || relay.sent(eventID) < 1 || calls.Load() != 1 {
		t.Fatalf("state = %+v, sent = %d, calls = %d", state, relay.sent(eventID), calls.Load())
	}
	if count := h.count(`SELECT count(*) FROM vetchium.federation_shard_event_watermarks
        WHERE country_shard_id = 102 AND aggregate_id = $1`, aggregateID); count != 1 {
		t.Fatalf("watermarks for the receiving number = %d", count)
	}
}

func TestShardEventForANumberNotHeldIsMisdirected(t *testing.T) {
	h, calls, aggregateID := shardHarness(t)
	receiver := h.receiver("sgp", nil)
	event := Event{
		EventID: mustNewUUID(t), SourceTenantID: "sgp", Kind: testShardKind,
		SourceCountryShardID:      101,
		DestinationCountryShardID: 103, AggregateType: "test_aggregate",
		AggregateID: aggregateID, AggregateVersion: 1,
		Payload: json.RawMessage(`{"display_name":"x"}`),
	}
	if _, err := receiver.Receive(context.Background(), event); !errors.Is(err, ErrMisdirected) {
		t.Fatalf("error = %v, want ErrMisdirected", err)
	}
	if calls.Load() != 0 || h.count(`SELECT count(*) FROM vetchium.federation_inbox
        WHERE event_id = $1`, event.EventID) != 0 {
		t.Fatal("a misdirected event was recorded or applied")
	}
}

func TestKindsRefuseTheOtherDestinationForm(t *testing.T) {
	h, calls, aggregateID := shardHarness(t)
	receiver := h.receiver("sgp", nil)
	toShard := Event{
		EventID: mustNewUUID(t), SourceTenantID: "sgp", Kind: testKind,
		SourceCountryShardID:      101,
		DestinationCountryShardID: 101, AggregateType: "test_aggregate",
		AggregateID: aggregateID, AggregateVersion: 1,
		Payload: json.RawMessage(`{"display_name":"x"}`),
	}
	if _, err := receiver.Receive(context.Background(), toShard); !errors.Is(err, ErrWrongDestinationForm) {
		t.Fatalf("principal kind to a number: %v", err)
	}
	toPrincipal := toShard
	toPrincipal.EventID = mustNewUUID(t)
	toPrincipal.Kind = testShardKind
	toPrincipal.Destination = h.user
	if _, err := receiver.Receive(context.Background(), toPrincipal); !errors.Is(err, ErrWrongDestinationForm) {
		t.Fatalf("number kind to a principal: %v", err)
	}
	if calls.Load() != 0 || h.calls.Load() != 0 {
		t.Fatal("a refused event was applied")
	}
}

func TestEnqueueRefusesAnAmbiguousOrInvalidDestination(t *testing.T) {
	h, _, aggregateID := shardHarness(t)
	q := sqlc.New(h.app)
	for name, destination := range map[string]Outgoing{
		"both":            {Destination: h.user, DestinationCountryShardID: 101},
		"neither":         {},
		"negative number": {DestinationCountryShardID: -1},
	} {
		outgoing := destination
		outgoing.Kind, outgoing.AggregateType = testShardKind, "test_aggregate"
		outgoing.AggregateID, outgoing.AggregateVersion = aggregateID, 1
		outgoing.Payload = namePayload{}
		if _, err := Enqueue(context.Background(), q, outgoing); err == nil {
			t.Errorf("%s: Enqueue accepted the destination", name)
		}
		if err := EnqueueAll(context.Background(), q, []Outgoing{outgoing}); err == nil {
			t.Errorf("%s: EnqueueAll accepted the destination", name)
		}
	}
}

func TestOutboxConstraintTiesTheDestinationTypeToItsColumns(t *testing.T) {
	h, _, aggregateID := shardHarness(t)
	for name, columns := range map[string]string{
		"number with a principal": `'country_shard', gen_random_uuid(), 101`,
		"number without a number": `'country_shard', NULL, NULL`,
		"principal with a number": `'org', gen_random_uuid(), 101`,
		"principal without a DID": `'org', NULL, NULL`,
	} {
		_, err := h.owner.Exec(context.Background(), `INSERT INTO vetchium.federation_outbox (
                event_id, kind, destination_principal_type, destination_principal_did,
                destination_country_shard_id, aggregate_type, aggregate_id,
                aggregate_version, payload_bytes)
            SELECT gen_random_uuid(), 'check', `+columns+`, 'check', $1, 1, '\x7b7d'`,
			aggregateID)
		if err == nil || !strings.Contains(err.Error(), "federation_outbox_destination_check") {
			t.Errorf("%s: error = %v, want the destination check", name, err)
		}
	}
}

// rowNumbers lists the distinct numbers of the rows that query selects.
func (h *harness) rowNumbers(query string, args ...any) string {
	h.t.Helper()
	var numbers string
	if err := h.owner.QueryRow(context.Background(),
		`SELECT COALESCE(string_agg(DISTINCT country_shard_id::text, ','), '')
        FROM (`+query+`) AS selected`, args...).Scan(&numbers); err != nil {
		h.t.Fatal(err)
	}
	return numbers
}

// A local event writes the destination's rows with its number, then moves the
// sender's outbox row with the sender's, each in a transaction of its own.
func TestLocalEventBetweenTwoNumbers(t *testing.T) {
	h := newHarness(t)
	destination := seedHubUserIn(t, h.owner, 3)
	aggregateID := dbvalue.FormatUUID(destination.DID)
	// The origin has the sender's number.
	h.origin = seedHubUserIn(t, h.owner, 2)
	eventID := h.enqueueFrom(2, destination, aggregateID, 1,
		namePayload{DisplayName: "After"})
	d := h.deliverer(h.receiver("sgp", DatabaseLocator{}),
		&scriptedRelay{}, nil)
	if state := h.deliver(d, eventID); !state.delivered {
		t.Fatalf("outbox = %+v", state)
	}
	event := dbvalue.FormatUUID(eventID)
	for name, check := range map[string]struct {
		want, query string
		argument    any
	}{
		"history": {"2", `SELECT country_shard_id
            FROM vetchium.federation_outbox_history
            WHERE event_id::text = $1`, event},
		"receipt": {"3", `SELECT country_shard_id
            FROM vetchium.federation_inbox WHERE event_id::text = $1`, event},
		"receipt audit": {"3", `SELECT country_shard_id
            FROM vetchium.audit_events
            WHERE action = 'federation.event.received' AND entity_id = $1`,
			event},
		"watermark": {"3", `SELECT country_shard_id
            FROM vetchium.federation_event_watermarks
            WHERE destination_principal_did = $1`, destination.DID},
	} {
		if got := h.rowNumbers(check.query, check.argument); got != check.want {
			t.Errorf("%s has number %q, want %s", name, got, check.want)
		}
	}
	shardtest.RequireWritten(t, h.owner, 3,
		[]string{"federation_inbox", "federation_event_watermarks", "audit_events"},
		`SELECT xmin::text FROM vetchium.federation_inbox
        WHERE event_id = $1`, eventID)
	shardtest.RequireWritten(t, h.owner, 2,
		[]string{"federation_outbox_history"},
		`SELECT xmin::text FROM vetchium.federation_outbox_history
        WHERE event_id = $1`, eventID)
}

// The events of two sender numbers leave in one relay call, and each row
// keeps its number.
func TestEventsOfTwoNumbersShareARelayCall(t *testing.T) {
	h := newHarness(t)
	remote := seedHubUser(t, h.owner)
	aggregateID := dbvalue.FormatUUID(remote.DID)
	first := h.enqueueFrom(2, remote, aggregateID, 1, namePayload{DisplayName: "A"})
	second := h.enqueueFrom(3, remote, aggregateID, 2, namePayload{DisplayName: "B"})
	applied := func(federationspec.RelayEventRequest) (Delivery, error) {
		return Delivery{Outcome: federationspec.EventApplied}, nil
	}
	relay := &scriptedRelay{fallback: applied}
	// This tenant homes neither principal.
	d := h.deliverer(h.receiver("sgp", principalLocator{}), relay, nil)
	h.makeDue(first)
	h.makeDue(second)
	if _, err := d.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	if relay.batchOf(first) < 0 || relay.batchOf(first) != relay.batchOf(second) {
		t.Fatalf("relay calls = %d and %d", relay.batchOf(first),
			relay.batchOf(second))
	}
	for want, eventID := range map[string]pgtype.UUID{"2": first, "3": second} {
		if got := h.rowNumbers(`SELECT country_shard_id
            FROM vetchium.federation_outbox_history WHERE event_id = $1`,
			eventID); got != want {
			t.Errorf("history has number %q, want %s", got, want)
		}
	}
}
