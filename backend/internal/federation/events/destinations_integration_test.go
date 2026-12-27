package events

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/dbvalue"
	"backend/internal/shardtest"
)

// unreadableTable holds nothing that a test asks for and cannot be loaded.
type unreadableTable struct{ shardtest.Holders }

func (unreadableTable) Refresh(context.Context) error {
	return errors.New("country_shards unavailable")
}

// A tenant applies an event only for a destination number that it holds. A
// table that cannot answer is a temporary failure, not a misdirected event.
func TestPrincipalEventForANumberNotHeldIsRefused(t *testing.T) {
	h := newRemoteHarness(t)
	receiver := h.receiver("usa1", fixedLocator(true))
	event := h.numberedEvent("sgp")

	receiver.config.Shards = unreadableTable{shardtest.Holders{101: "sgp"}}
	if _, err := receiver.Receive(context.Background(), event); err == nil ||
		errors.Is(err, ErrMisdirected) {
		t.Fatalf("with an unreadable table = %v", err)
	}
	receiver.config.Shards = shardtest.Holders{101: "sgp", 102: "deu"}
	if _, err := receiver.Receive(context.Background(), event); !errors.Is(
		err, ErrMisdirected,
	) {
		t.Fatalf("with the number at another tenant = %v", err)
	}
	if h.receipts(event.EventID) != 0 || h.calls.Load() != 0 {
		t.Fatal("a refused event left a receipt or ran its handler")
	}
}

// The deliverer relays a number that its copy does not give it without loading
// the table, so events to other tenants leave while the directory is down.
func TestAnUnreadableTableDoesNotHoldBackTheRelay(t *testing.T) {
	h := newHarness(t)
	relay := &scriptedRelay{fallback: func(
		federationspec.RelayEventRequest,
	) (Delivery, error) {
		return Delivery{Outcome: federationspec.EventApplied}, nil
	}}
	receiver := h.receiver("sgp", nil)
	receiver.config.Shards = unreadableTable{shardtest.Holders{}}
	d := h.deliverer(receiver, relay, nil)
	eventID := h.enqueue(1, namePayload{DisplayName: "Away"})

	if state := h.deliver(d, eventID); !state.delivered ||
		relay.sent(eventID) != 1 {
		t.Fatalf("state = %+v, sent = %d", state, relay.sent(eventID))
	}
}

// A destination row can remain here after its number left this tenant; the
// event then goes to the tenant that holds the number now.
func TestLocalRowOfANumberHeldElsewhereIsRelayed(t *testing.T) {
	h := newRemoteHarness(t)
	remote := h.receiver("usa1", fixedLocator(true))
	relay := &scriptedRelay{fallback: peerRelay(t, remote, "sgp")}
	d := h.deliverer(h.receiver("sgp", nil), relay, nil)
	eventID := h.enqueue(1, namePayload{DisplayName: "Moved"})

	if state := h.deliver(d, eventID); !state.delivered ||
		relay.sent(eventID) != 1 || h.displayName() != "Moved" {
		t.Fatalf("state = %+v, sent = %d", state, relay.sent(eventID))
	}
}

// A number with more due events than a batch takes turns with the others, and
// one run delivers them all.
func TestABusyNumberDoesNotHoldBackAnother(t *testing.T) {
	h := newHarness(t)
	var busy []pgtype.UUID
	for i := range 250 {
		busy = append(busy, h.enqueueFrom(2, h.user,
			fmt.Sprintf("busy-%d-%s", i, h.aggregateID()), 1, namePayload{}))
	}
	quiet := h.enqueueFrom(3, h.user, "quiet-"+h.aggregateID(), 1, namePayload{})
	relay := &scriptedRelay{fallback: func(
		federationspec.RelayEventRequest,
	) (Delivery, error) {
		return Delivery{Outcome: federationspec.EventApplied}, nil
	}}
	// This tenant homes no principal, so every event goes to the relay.
	d := h.deliverer(h.receiver("sgp", principalLocator{}), relay, nil)
	if _, err := d.Deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := relay.batchOf(quiet); got != 1 {
		t.Fatalf("the quiet number's event left in relay call %d, want 1", got)
	}
	for _, eventID := range busy {
		if relay.batchOf(eventID) < 0 {
			t.Fatal("one run left an event of the busy number")
		}
	}
}

// One sender's version never supersedes another's: the watermark names the
// origin, so an account cannot silence the real owner of an aggregate.
func TestAForeignVersionDoesNotSupersedeTheOwner(t *testing.T) {
	h := newRemoteHarness(t)
	owner := h.origin
	did, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	foreign := Principal{Type: directoryspec.PrincipalHubUser, DID: did}
	h.directory.home(foreign, "sgp")
	receiver := h.receiver("usa1", fixedLocator(true))
	receive := func(origin Principal, version int64) {
		t.Helper()
		h.origin = origin
		event := h.numberedEvent("sgp")
		event.AggregateVersion = version
		outcome, err := receiver.Receive(context.Background(), event)
		if err != nil || outcome != federationspec.EventApplied {
			t.Fatalf("version %d = %q, %v", version, outcome, err)
		}
	}
	receive(foreign, 1_000_000)
	receive(owner, 1)
}
