package events

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/dbvalue"
	"backend/internal/shardtest"
)

// movingTable is the old copy until it is loaded again, then the current one.
type movingTable struct {
	old, current shardtest.Holders
	refreshes    atomic.Int32
}

func (t *movingTable) Refresh(context.Context) error {
	t.refreshes.Add(1)
	return nil
}

func (t *movingTable) Tenant(
	number directoryspec.CountryShardID,
) (directoryspec.TenantID, bool) {
	if t.refreshes.Load() == 0 {
		return t.old.Tenant(number)
	}
	return t.current.Tenant(number)
}

// numberedEvent is an event from number 101 to the harness user.
func (h *harness) numberedEvent(source string) Event {
	h.t.Helper()
	return Event{
		EventID: mustNewUUID(h.t), SourceTenantID: source,
		SourceCountryShardID: 101, DestinationCountryShardID: remoteNumber,
		Kind: testKind, Destination: h.user, AggregateType: "test_aggregate",
		AggregateID: h.aggregateID(), AggregateVersion: 1,
		Payload: json.RawMessage(`{"display_name":"Numbered"}`),
	}
}

func (h *harness) receipts(eventID pgtype.UUID) int {
	return h.count(`SELECT count(*) FROM vetchium.federation_inbox
        WHERE event_id = $1`, eventID)
}

func TestAnOldTableNeverRefusesASender(t *testing.T) {
	h := newRemoteHarness(t)
	receiver := h.receiver("usa1", fixedLocator(true))
	table := &movingTable{
		old:     shardtest.Holders{101: "ind1", 102: "usa1"},
		current: shardtest.Holders{101: "sgp", 102: "usa1"},
	}
	receiver.config.Shards = table
	outcome, err := receiver.Receive(context.Background(), h.numberedEvent("sgp"))
	if err != nil || outcome != federationspec.EventApplied ||
		table.refreshes.Load() != 1 {
		t.Fatalf("outcome = %q, %v, refreshes = %d",
			outcome, err, table.refreshes.Load())
	}

	// A tenant that claims another's number is refused by the current table.
	spoofed := h.numberedEvent("deu")
	spoofed.AggregateVersion = 2
	table.refreshes.Store(0)
	if _, err := receiver.Receive(context.Background(), spoofed); !errors.Is(
		err, ErrOriginMismatch,
	) || table.refreshes.Load() != 1 || h.receipts(spoofed.EventID) != 0 {
		t.Fatalf("spoofed number = %v, refreshes = %d", err, table.refreshes.Load())
	}
}

func TestAnEventWaitsForTheDirectory(t *testing.T) {
	h := newRemoteHarness(t)
	receiver := h.receiver("usa1", fixedLocator(true))
	event := h.numberedEvent("sgp")
	h.directory.err = errors.New("directory down")
	_, err := receiver.Receive(context.Background(), event)
	if err == nil || errors.Is(err, ErrOriginMismatch) ||
		h.receipts(event.EventID) != 0 || h.calls.Load() != 0 {
		t.Fatalf("directory down = %v", err)
	}
	h.directory.err = nil
	outcome, err := receiver.Receive(context.Background(), event)
	if err != nil || outcome != federationspec.EventApplied {
		t.Fatalf("after recovery = %q, %v", outcome, err)
	}
}

// The tenant that holds a number now may repeat what the former holder sent.
func TestTheNewHolderOfANumberRepeatsAsADuplicate(t *testing.T) {
	h := newRemoteHarness(t)
	receiver := h.receiver("usa1", fixedLocator(true))
	event := h.numberedEvent("sgp")
	if outcome, err := receiver.Receive(context.Background(), event); err != nil ||
		outcome != federationspec.EventApplied {
		t.Fatalf("first = %q, %v", outcome, err)
	}
	receiver.config.Shards = shardtest.Holders{101: "deu", 102: "usa1"}
	moved := event
	moved.SourceTenantID = "deu"
	if outcome, err := receiver.Receive(context.Background(), moved); err != nil ||
		outcome != federationspec.EventDuplicate || h.calls.Load() != 1 {
		t.Fatalf("new holder = %q, %v", outcome, err)
	}
	if _, err := receiver.Receive(context.Background(), event); !errors.Is(
		err, ErrOriginMismatch,
	) {
		t.Fatalf("former holder = %v", err)
	}
}

func TestABatchRefusesOnlyItsMisdirectedEvent(t *testing.T) {
	h, calls, aggregateID := shardHarness(t)
	receiver := h.receiver("usa1", fixedLocator(true))
	table := &movingTable{
		old:     shardtest.Holders{101: "sgp"},
		current: shardtest.Holders{101: "sgp", 102: "usa1", 103: "deu"},
	}
	receiver.config.Shards = table
	event := func(number int32, version int64) Event {
		return Event{
			EventID: mustNewUUID(t), SourceTenantID: "sgp",
			SourceCountryShardID: 101, DestinationCountryShardID: number,
			Kind: testShardKind, AggregateType: "test_aggregate",
			AggregateID: aggregateID, AggregateVersion: version,
			Payload: json.RawMessage(`{"display_name":"x"}`),
		}
	}
	batch := []Event{event(102, 1), event(103, 2), event(102, 3)}
	answers := receiver.ReceiveBatch(context.Background(), batch)
	if answers[0].Err != nil || !errors.Is(answers[1].Err, ErrMisdirected) ||
		answers[2].Err != nil || calls.Load() != 2 {
		t.Fatalf("answers = %+v, calls = %d", answers, calls.Load())
	}
	if table.refreshes.Load() != 1 || h.receipts(batch[1].EventID) != 0 {
		t.Fatalf("refreshes = %d", table.refreshes.Load())
	}
}

// A stop between the apply and the completion of the outbox row leaves the
// event pending; the redelivery finds the receipt and applies nothing.
func TestAStopBeforeCompletionAppliesOnce(t *testing.T) {
	for name, origin := range map[string]int32{"same number": 101, "two numbers": 2} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.origin = seedHubUserIn(t, h.owner, origin)
			destination := seedHubUser(t, h.owner)
			eventID := h.enqueueFrom(origin, destination,
				dbvalue.FormatUUID(destination.DID), 1,
				namePayload{DisplayName: "Once"})
			stop := h.stopCompletion(eventID)
			d := h.deliverer(h.receiver("sgp", DatabaseLocator{}),
				failingRelay(t), nil)
			h.makeDue(eventID)
			if _, err := d.Deliver(context.Background()); err == nil {
				t.Fatal("the completion did not fail")
			}
			if h.outbox(eventID).delivered || h.receipts(eventID) != 1 ||
				h.calls.Load() != 1 {
				t.Fatalf("after the stop: %d receipts, %d calls",
					h.receipts(eventID), h.calls.Load())
			}
			stop()
			if state := h.deliver(d, eventID); !state.delivered {
				t.Fatalf("outbox = %+v", state)
			}
			if h.calls.Load() != 1 ||
				h.historyOutcome(eventID) != string(federationspec.EventDuplicate) {
				t.Fatalf("calls = %d, outcome = %q",
					h.calls.Load(), h.historyOutcome(eventID))
			}
		})
	}
}

// stopCompletion makes moving eventID to the history fail until the returned
// function is called.
func (h *harness) stopCompletion(eventID pgtype.UUID) func() {
	h.t.Helper()
	exec := func(sql string) {
		h.t.Helper()
		if _, err := h.owner.Exec(context.Background(), sql); err != nil {
			h.t.Fatal(err)
		}
	}
	remove := func() {
		exec(`DROP TRIGGER IF EXISTS test_stop_completion
            ON vetchium.federation_outbox_history`)
		exec(`DROP FUNCTION IF EXISTS vetchium.test_stop_completion()`)
	}
	h.t.Cleanup(remove)
	exec(`CREATE FUNCTION vetchium.test_stop_completion() RETURNS trigger
        LANGUAGE plpgsql AS $$
        BEGIN RAISE EXCEPTION 'stopped before completion'; END $$`)
	exec(`CREATE TRIGGER test_stop_completion
        BEFORE INSERT ON vetchium.federation_outbox_history
        FOR EACH ROW WHEN (NEW.event_id = '` + dbvalue.FormatUUID(eventID) + `')
        EXECUTE FUNCTION vetchium.test_stop_completion()`)
	return remove
}
