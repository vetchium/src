package mesh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"backend/internal/directoryclient/directorytest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
	"backend/internal/federation/events"
	"backend/internal/meshapi"
	"backend/internal/meshidentity"
)

// originDirectory homes every principal at one tenant and counts lookups.
type originDirectory struct {
	home  string
	calls atomic.Int32
}

func (d *originDirectory) ResolvePrincipal(
	_ context.Context, request directoryspec.ResolvePrincipalRequest,
) (directoryclient.PrincipalRoute, *problem.Details, error) {
	d.calls.Add(1)
	return directoryclient.PrincipalRoute{
		ResolvePrincipalResponse: directoryspec.ResolvePrincipalResponse{
			PrincipalType: request.PrincipalType,
			PrincipalDID:  request.PrincipalDID,
		},
		HomeTenantID: directoryspec.TenantID(d.home),
	}, nil, nil
}

type eventLocator bool

func (l eventLocator) CountryShard(
	context.Context, *sqlc.Queries, events.Principal,
) (int32, error) {
	if l {
		return 1, nil
	}
	return 0, nil
}

// eventPeerHandlerStub delivers to a destination's real peer handler as the
// calling tenant, as the mutual-TLS listener and its middleware would.
type eventPeerHandlerStub struct {
	destination *meshapi.Server
	caller      directoryspec.TenantID
}

func (p eventPeerHandlerStub) DeliverBatch(
	ctx context.Context, _ directoryspec.TenantID,
	requests []federationspec.DeliverEventRequest,
) ([]events.Delivery, error) {
	body, err := json.Marshal(federationspec.DeliverEventsRequest{Events: requests})
	if err != nil {
		return nil, err
	}
	httpRequest := httptest.NewRequestWithContext(
		meshidentity.WithTenant(ctx, p.caller), http.MethodPost,
		"/api/mesh/events/deliver-batch", bytes.NewReader(body),
	)
	httpRequest.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	PeerDeliverEvents(p.destination)(recorder, httpRequest)
	if recorder.Code != http.StatusOK {
		return nil, errors.New(recorder.Body.String())
	}
	var response federationspec.DeliverEventsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		return nil, err
	}
	deliveries := make([]events.Delivery, len(response.Results))
	for i, result := range response.Results {
		deliveries[i] = events.Delivery{
			Outcome: result.Outcome, Problem: result.Problem,
		}
	}
	return deliveries, nil
}

func TestOutboxEventAcrossTenantsIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	owner, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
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
	defer app.Close()

	orgDID, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	eventID, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	text := dbvalue.FormatUUID(orgDID)
	defer func() {
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE entity_id = $1`, dbvalue.FormatUUID(eventID))
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.federation_inbox
            WHERE aggregate_id = $1`, text)
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.federation_event_watermarks
            WHERE destination_principal_did = $1`, orgDID)
	}()

	var calls atomic.Int32
	registry := events.NewRegistry()
	// The event reports on its destination Org, which the receiver's
	// directory homes at the sending tenant unless originHome changes.
	registry.Register("test-org-projected",
		func(context.Context, pgx.Tx, events.Event) error {
			calls.Add(1)
			return nil
		},
		func(event events.Event) (events.Principal, bool) {
			return event.Destination, true
		})
	origins := &originDirectory{home: "sgp"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	destination := &meshapi.Server{
		Runtime: apiserver.New(app, log), TenantID: "usa1",
		Events: events.NewReceiver(events.ReceiverConfig{
			Pool: app, TenantID: "usa1", Source: "mesh-api",
			Registry: registry, Locator: eventLocator(true),
			Directory: origins,
		}),
	}
	var lookups atomic.Int32
	home := "usa1"
	coordinator := httptest.NewServer(directorytest.Handler(
		func(w http.ResponseWriter, r *http.Request) {
			lookups.Add(1)
			var request directoryspec.ResolvePrincipalRequest
			_ = json.NewDecoder(r.Body).Decode(&request)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(directoryspec.ResolvePrincipalResponse{
				PrincipalType:       request.PrincipalType,
				PrincipalDID:        request.PrincipalDID,
				CountryShardID:      directorytest.ShardOf(directoryspec.TenantID(home)),
				CountryShardVersion: 1,
			})
		},
	))
	defer coordinator.Close()
	relay := &meshapi.Server{
		Runtime: apiserver.New(app, log), TenantID: "sgp",
		Credential: testCredential,
		Directory: directoryclient.New(
			coordinator.URL, "/directory", "", time.Second,
		),
		EventPeers: eventPeerHandlerStub{destination: destination, caller: "sgp"},
		Events: events.NewReceiver(events.ReceiverConfig{
			Pool: app, TenantID: "sgp", Source: "mesh-api",
			Registry: registry, Locator: eventLocator(true),
			Directory: origins,
		}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mesh/events/deliver-batch", RelayDeliverEvents(relay))
	relayHTTP := httptest.NewServer(mux)
	defer relayHTTP.Close()
	client := events.NewRelay(relayHTTP.URL, testCredential, time.Second)

	wire := federationspec.DeliverEventRequest{
		EventID:                  federationspec.EventID(dbvalue.FormatUUID(eventID)),
		Kind:                     "test-org-projected",
		DestinationPrincipalType: directoryspec.PrincipalOrg,
		DestinationPrincipalDID:  directoryspec.PrincipalDID(text),
		AggregateType:            "test_aggregate", AggregateID: text,
		AggregateVersion: 1, Payload: json.RawMessage(`{"note":"<hello>"}`),
	}
	deliver := func(requests ...federationspec.DeliverEventRequest) []events.Delivery {
		t.Helper()
		deliveries, err := client.DeliverBatch(ctx, requests)
		if err != nil || len(deliveries) != len(requests) {
			t.Fatalf("deliveries = %+v, err = %v", deliveries, err)
		}
		return deliveries
	}
	for _, want := range []federationspec.EventDeliveryOutcome{
		federationspec.EventApplied, federationspec.EventDuplicate,
	} {
		delivery := deliver(wire)[0]
		if delivery.Outcome != want || delivery.Problem != nil || calls.Load() != 1 {
			t.Fatalf("delivery = %+v, calls = %d", delivery, calls.Load())
		}
	}
	var source string
	if err := owner.QueryRow(ctx, `SELECT source_tenant_id
        FROM vetchium.federation_inbox WHERE event_id = $1`, eventID).
		Scan(&source); err != nil || source != "sgp" {
		t.Fatalf("receipt source = %q, %v", source, err)
	}

	// One call carries a new event, a changed one, and an unknown kind. Each
	// is answered alone; the shared destination and origin are each looked up
	// once.
	changed := wire
	changed.Payload = json.RawMessage(`{"note":"changed"}`)
	unknown := wire
	unknown.EventID = "c0a3a3c4-5b6d-4e7f-8a9b-0c1d2e3f4a5b"
	unknown.Kind = "test-unregistered"
	fresh := wire
	fresh.EventID = "c0a3a3c4-5b6d-4e7f-8a9b-0c1d2e3f4a5e"
	fresh.AggregateVersion = 2
	defer func() {
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE entity_id = $1`, string(fresh.EventID))
	}()
	lookups.Store(0)
	origins.calls.Store(0)
	mixed := deliver(fresh, changed, unknown)
	if mixed[0].Outcome != federationspec.EventApplied ||
		mixed[1].Problem == nil || mixed[1].Problem.Type != federationproblem.EventConflictError.Type ||
		mixed[2].Problem == nil || mixed[2].Problem.Type != problem.ValidationFailedError.Type ||
		len(mixed[2].Problem.Fields) != 1 || mixed[2].Problem.Fields[0] != "kind" {
		t.Fatalf("mixed batch = %+v", mixed)
	}
	if lookups.Load() != 1 || origins.calls.Load() != 1 || calls.Load() != 2 {
		t.Fatalf("destination lookups = %d, origin lookups = %d, applied = %d",
			lookups.Load(), origins.calls.Load(), calls.Load())
	}

	forged := wire
	forged.EventID = "c0a3a3c4-5b6d-4e7f-8a9b-0c1d2e3f4a5d"
	origins.home = "deu"
	if delivery := deliver(forged)[0]; delivery.Problem == nil ||
		delivery.Problem.Type != federationproblem.EventOriginMismatchError.Type {
		t.Fatalf("forged origin = %+v", delivery)
	}
	origins.home = "sgp"
	if calls.Load() != 2 {
		t.Fatalf("a forged event applied: calls = %d", calls.Load())
	}

	// A destination this tenant homes is received in process, as sgp.
	home = "sgp"
	local := wire
	local.EventID = "c0a3a3c4-5b6d-4e7f-8a9b-0c1d2e3f4a60"
	local.AggregateVersion = 3
	defer func() {
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE entity_id = $1`, string(local.EventID))
	}()
	if delivery := deliver(local)[0]; delivery.Outcome != federationspec.EventApplied {
		t.Fatalf("local event = %+v", delivery)
	}
	home = "usa1"

	misdirected := wire
	misdirected.EventID = "c0a3a3c4-5b6d-4e7f-8a9b-0c1d2e3f4a5c"
	destination.Events = events.NewReceiver(events.ReceiverConfig{
		Pool: app, TenantID: "usa1", Source: "mesh-api",
		Registry: registry, Locator: eventLocator(false),
	})
	if delivery := deliver(misdirected)[0]; delivery.Problem == nil ||
		delivery.Problem.Type != federationproblem.DestinationMisdirectedError.Type {
		t.Fatalf("misdirected = %+v", delivery)
	}
	if count := func() int {
		var count int
		_ = owner.QueryRow(ctx, `SELECT count(*) FROM vetchium.federation_inbox
            WHERE aggregate_id = $1`, text).Scan(&count)
		return count
	}(); count != 3 {
		t.Fatalf("inbox receipts = %d, want 3", count)
	}
}
