package events

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/dbvalue"
	"backend/internal/federation/meshwire"
)

func testDestination(t *testing.T) Principal {
	t.Helper()
	did, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return Principal{Type: directoryspec.PrincipalHubUser, DID: did}
}

func TestEnqueueRejectsInvalidEventsBeforeWriting(t *testing.T) {
	t.Parallel()
	valid := Outgoing{
		Kind: "test-event", Destination: testDestination(t),
		AggregateType: "test_aggregate", AggregateID: "aggregate",
		AggregateVersion: 1, Payload: map[string]int{"value": 1},
	}
	for name, change := range map[string]func(*Outgoing){
		"kind":           func(o *Outgoing) { o.Kind = "Bad_Kind" },
		"destination":    func(o *Outgoing) { o.Destination.Type = "admin" },
		"aggregate type": func(o *Outgoing) { o.AggregateType = "Bad-Type" },
		"aggregate id":   func(o *Outgoing) { o.AggregateID = " " },
		"version":        func(o *Outgoing) { o.AggregateVersion = 0 },
		"array payload":  func(o *Outgoing) { o.Payload = []int{1} },
		"unencodable":    func(o *Outgoing) { o.Payload = func() {} },
	} {
		event := valid
		change(&event)
		// A nil transaction proves nothing was written.
		if _, err := Enqueue(context.Background(), nil, event); err == nil {
			t.Errorf("%s: invalid event enqueued", name)
		}
	}
}

func TestRegistryRefusesInvalidAndDuplicateKinds(t *testing.T) {
	t.Parallel()
	handler := func(context.Context, pgx.Tx, Event) error { return nil }
	registry := NewRegistry()
	origin := func(Event) (Principal, bool) { return Principal{}, false }
	registry.Register("test-event", handler, origin)
	for name, register := range map[string]func(){
		"duplicate":   func() { registry.Register("test-event", handler, origin) },
		"invalid":     func() { registry.Register("Test_Event", handler, origin) },
		"nil handler": func() { registry.Register("test-other", nil, origin) },
		"nil origin":  func() { registry.Register("test-other", handler, nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s registration did not panic", name)
				}
			}()
			register()
		}()
	}
	if _, ok := registry.registration("test-event"); !ok {
		t.Fatal("registered kind missing")
	}
	if _, ok := (*Registry)(nil).registration("test-event"); ok {
		t.Fatal("nil registry found a handler")
	}
}

func TestDigestCoversEveryFieldButNotEncoding(t *testing.T) {
	t.Parallel()
	event := Event{
		Kind: "test-event", Destination: testDestination(t),
		AggregateType: "test_aggregate", AggregateID: "aggregate",
		AggregateVersion: 2, Payload: json.RawMessage(`{"b":1,"a":"x"}`),
	}
	base, err := digest(event)
	if err != nil {
		t.Fatal(err)
	}
	reencoded := event
	reencoded.Payload = json.RawMessage(` { "a" : "x", "b" : 1 } `)
	if same, err := digest(reencoded); err != nil || string(same) != string(base) {
		t.Fatalf("re-encoded payload changed the digest: %v", err)
	}
	for name, change := range map[string]func(*Event){
		"kind":           func(e *Event) { e.Kind = "test-other" },
		"destination":    func(e *Event) { e.Destination = testDestination(t) },
		"aggregate type": func(e *Event) { e.AggregateType = "test_other" },
		"aggregate id":   func(e *Event) { e.AggregateID = "other" },
		"version":        func(e *Event) { e.AggregateVersion = 3 },
		"payload":        func(e *Event) { e.Payload = json.RawMessage(`{"a":"y","b":1}`) },
	} {
		changed := event
		change(&changed)
		if other, err := digest(changed); err != nil || string(other) == string(base) {
			t.Errorf("%s change kept the digest: %v", name, err)
		}
	}
}

func TestNumberDestinationsDifferInTheDigestAndRoundTripTheWire(t *testing.T) {
	t.Parallel()
	eventID, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	event := Event{
		EventID: eventID, Kind: "test-event", SourceCountryShardID: 103,
		DestinationCountryShardID: 101,
		AggregateType:             "test_aggregate", AggregateID: "aggregate",
		AggregateVersion: 2, Payload: json.RawMessage(`{"a":1}`),
	}
	base, err := digest(event)
	if err != nil {
		t.Fatal(err)
	}
	other := event
	other.DestinationCountryShardID = 102
	if changed, err := digest(other); err != nil || string(changed) == string(base) {
		t.Fatalf("another number kept the digest: %v", err)
	}
	source := event
	source.SourceCountryShardID = 104
	if changed, err := digest(source); err != nil || string(changed) == string(base) {
		t.Fatalf("another source number kept the digest: %v", err)
	}
	request := wireRequest(event)
	if request.DestinationPrincipalType != "" || request.DestinationPrincipalDID != "" ||
		request.DestinationCountryShardID == nil ||
		*request.DestinationCountryShardID != 101 || len(request.Validate()) != 0 {
		t.Fatalf("wire request = %+v, %v", request, request.Validate())
	}
	back, err := FromWire(federationspec.DeliverEventRequest{
		EventEnvelope:             request.EventEnvelope,
		DestinationCountryShardID: *request.DestinationCountryShardID,
	}, "usa1")
	if err != nil || back.DestinationCountryShardID != 101 ||
		back.SourceCountryShardID != 103 || back.Destination != (Principal{}) {
		t.Fatalf("round trip = %+v, %v", back, err)
	}
}

func TestWireRequestRoundTrips(t *testing.T) {
	t.Parallel()
	eventID, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	event := Event{
		EventID: eventID, Kind: "test-event", Destination: testDestination(t),
		SourceCountryShardID: 102, DestinationCountryShardID: 101,
		AggregateType: "test_aggregate", AggregateID: "aggregate",
		AggregateVersion: 7, Payload: json.RawMessage(`{"a":1}`),
	}
	// A relayed principal event names no number; mesh-api adds it.
	relayed := wireRequest(event)
	if fields := relayed.Validate(); len(fields) != 0 ||
		relayed.DestinationCountryShardID != nil {
		t.Fatalf("relay request = %+v, %v", relayed, fields)
	}
	request := federationspec.DeliverEventRequest{
		EventEnvelope: relayed.EventEnvelope, DestinationCountryShardID: 101,
	}
	if fields := request.Validate(); len(fields) != 0 {
		t.Fatalf("wire request invalid: %v", fields)
	}
	back, err := FromWire(request, "usa1")
	if err != nil || back.EventID != event.EventID ||
		back.SourceCountryShardID != 102 || back.DestinationCountryShardID != 101 ||
		back.Destination != event.Destination || back.SourceTenantID != "usa1" ||
		back.AggregateVersion != 7 || string(back.Payload) != `{"a":1}` {
		t.Fatalf("round trip = %+v, %v", back, err)
	}
}

func testRequest() federationspec.DeliverEventRequest {
	return federationspec.DeliverEventRequest{
		EventEnvelope: federationspec.EventEnvelope{
			EventID: "f4847331-5a4f-4eae-a5f4-cc131b0cd270", Kind: "test-event",
			SourceCountryShardID:     101,
			DestinationPrincipalType: directoryspec.PrincipalOrg,
			DestinationPrincipalDID:  "018f7e32-7b5a-7d31-8fd0-f7e2a852f144",
			AggregateType:            "test_aggregate", AggregateID: "aggregate",
			AggregateVersion: 1, Payload: json.RawMessage(`{"value":1}`),
		},
		DestinationCountryShardID: 102,
	}
}

func testRelayRequest() federationspec.RelayEventRequest {
	return federationspec.RelayEventRequest{
		EventEnvelope: testRequest().EventEnvelope,
	}
}

func writeProblem(w http.ResponseWriter, details problem.Details) {
	w.Header().Set("Content-Type", problem.MediaType)
	w.WriteHeader(details.Status)
	_ = json.NewEncoder(w).Encode(details)
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

// batchBody answers testRequest with the given result JSON.
func batchBody(result string) string {
	return `{"results":[` + result + `]}`
}

const testResultID = `"event_id":"f4847331-5a4f-4eae-a5f4-cc131b0cd270"`

func problemResult(details problem.Details) string {
	encoded, _ := json.Marshal(details)
	return `{` + testResultID + `,"problem":` + string(encoded) + `}`
}

func TestRelayClientClassifiesAnswers(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		respond func(http.ResponseWriter)
		check   func([]Delivery, error) bool
	}{
		{"receipt", func(w http.ResponseWriter) {
			writeJSON(w, batchBody(`{`+testResultID+`,"outcome":"superseded"}`))
		}, func(d []Delivery, err error) bool {
			return err == nil && len(d) == 1 &&
				d[0].Outcome == federationspec.EventSuperseded && d[0].Problem == nil
		}},
		{"per-event problem is an answer", func(w http.ResponseWriter) {
			writeJSON(w, batchBody(problemResult(federationproblem.EventConflictError)))
		}, func(d []Delivery, err error) bool {
			return err == nil && len(d) == 1 && d[0].Outcome == "" &&
				d[0].Problem != nil && d[0].Problem.Status == 409
		}},
		{"rejected credential", func(w http.ResponseWriter) {
			writeProblem(w,
				coordinatorproblem.MeshRelayAuthenticationRequiredError)
		}, func(_ []Delivery, err error) bool { return err != nil }},
		{"whole-request refusal", func(w http.ResponseWriter) {
			writeProblem(w, problem.ValidationFailedError)
		}, func(_ []Delivery, err error) bool { return err != nil }},
		{"unknown outcome", func(w http.ResponseWriter) {
			writeJSON(w, batchBody(`{`+testResultID+`,"outcome":"delivered"}`))
		}, func(_ []Delivery, err error) bool { return err != nil }},
		{"outcome and problem", func(w http.ResponseWriter) {
			writeJSON(w, batchBody(`{`+testResultID+`,"outcome":"applied","problem":`+
				`{"type":"t","title":"T","status":409}}`))
		}, func(_ []Delivery, err error) bool { return err != nil }},
		{"neither outcome nor problem", func(w http.ResponseWriter) {
			writeJSON(w, batchBody(`{`+testResultID+`}`))
		}, func(_ []Delivery, err error) bool { return err != nil }},
		{"another event", func(w http.ResponseWriter) {
			writeJSON(w, batchBody(
				`{"event_id":"c0a3a3c4-5b6d-4e7f-8a9b-0c1d2e3f4a5b","outcome":"applied"}`))
		}, func(_ []Delivery, err error) bool { return err != nil }},
		{"missing result", func(w http.ResponseWriter) {
			writeJSON(w, `{"results":[]}`)
		}, func(_ []Delivery, err error) bool { return err != nil }},
		{"extra result field", func(w http.ResponseWriter) {
			writeJSON(w, batchBody(`{`+testResultID+`,"outcome":"applied","extra":1}`))
		}, func(_ []Delivery, err error) bool { return err != nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					var request federationspec.RelayEventsRequest
					if r.URL.Path != "/mesh/events/deliver-batch" ||
						r.Header.Get("Authorization") != "Bearer secret" ||
						json.NewDecoder(r.Body).Decode(&request) != nil ||
						len(request.Events) != 1 ||
						request.Events[0].EventID != testRequest().EventID {
						t.Errorf("request = %s %q", r.URL.Path,
							r.Header.Get("Authorization"))
					}
					test.respond(w)
				},
			))
			defer server.Close()
			client := NewRelay(server.URL+"/", "secret", time.Second)
			deliveries, err := client.DeliverBatch(
				context.Background(),
				[]federationspec.RelayEventRequest{testRelayRequest()},
			)
			if !test.check(deliveries, err) {
				t.Fatalf("deliveries = %+v, err = %v", deliveries, err)
			}
		})
	}
}

func TestRelayClientConnectionFailureRetries(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	client := NewRelay("http://"+address, "secret", time.Second)
	if _, err := client.DeliverBatch(
		context.Background(),
		[]federationspec.RelayEventRequest{testRelayRequest()},
	); !errors.Is(err, meshwire.ErrNotSent) {
		t.Fatalf("err = %v, want not sent", err)
	}
}

func TestPeerClientAnswersEachEvent(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		respond func(http.ResponseWriter)
		check   func([]Delivery, error) bool
	}{
		{"receipt", func(w http.ResponseWriter) {
			writeJSON(w, batchBody(`{`+testResultID+`,"outcome":"applied"}`))
		}, func(d []Delivery, err error) bool {
			return err == nil && len(d) == 1 && d[0].Outcome == federationspec.EventApplied
		}},
		{"misdirected event", func(w http.ResponseWriter) {
			writeJSON(w, batchBody(
				problemResult(federationproblem.DestinationMisdirectedError)))
		}, func(d []Delivery, err error) bool {
			return err == nil && len(d) == 1 && d[0].Problem != nil &&
				d[0].Problem.Status == 421
		}},
		{"server error", func(w http.ResponseWriter) {
			writeProblem(w, problem.InternalServerError)
		}, func(_ []Delivery, err error) bool {
			return errors.Is(err, meshwire.ErrOutcomeUnknown)
		}},
		{"unreadable answer", func(w http.ResponseWriter) {
			writeJSON(w, `{"results":[]}`)
		}, func(_ []Delivery, err error) bool {
			return errors.Is(err, meshwire.ErrOutcomeUnknown)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "" {
						t.Error("peer request carried a relay credential")
					}
					test.respond(w)
				},
			))
			defer server.Close()
			client := &PeerClient{
				baseTLS: &tls.Config{MinVersion: tls.VersionTLS12},
				timeout: time.Second,
				endpoint: func(directoryspec.TenantID) string {
					return server.URL
				},
			}
			deliveries, err := client.DeliverBatch(
				context.Background(), "usa1",
				[]federationspec.DeliverEventRequest{testRequest()},
			)
			if !test.check(deliveries, err) {
				t.Fatalf("deliveries = %+v, err = %v", deliveries, err)
			}
		})
	}
}

func TestPeerClientRejectsAnInvalidTenantBeforeSending(t *testing.T) {
	t.Parallel()
	client := NewPeer(&tls.Config{MinVersion: tls.VersionTLS12}, time.Second)
	if _, err := client.DeliverBatch(
		context.Background(), "US", []federationspec.DeliverEventRequest{testRequest()},
	); !errors.Is(err, meshwire.ErrNotSent) {
		t.Fatalf("err = %v, want not sent", err)
	}
}

func TestForEachBoundsConcurrency(t *testing.T) {
	t.Parallel()
	var running, peak, done atomic.Int32
	ForEach(3, 20, func(int) {
		now := running.Add(1)
		for {
			seen := peak.Load()
			if now <= seen || peak.CompareAndSwap(seen, now) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		running.Add(-1)
		done.Add(1)
	})
	if done.Load() != 20 || peak.Load() > 3 || peak.Load() < 2 {
		t.Fatalf("done = %d, peak = %d", done.Load(), peak.Load())
	}
}

func TestShareWatermarkRefusesUnregisteredAndSelfKinds(t *testing.T) {
	registry := NewRegistry()
	handler := func(context.Context, pgx.Tx, Event) error { return nil }
	origin := func(Event) (Principal, bool) { return Principal{}, false }
	registry.Register(federationspec.HubApplicationChangedKind, handler, origin)
	registry.Register(federationspec.HubApplicationRemovedKind, handler, origin)
	registry.ShareWatermark(
		federationspec.HubApplicationRemovedKind, federationspec.HubApplicationChangedKind)
	entry, _ := registry.registration(federationspec.HubApplicationRemovedKind)
	if entry.watermarkKind != federationspec.HubApplicationChangedKind {
		t.Fatalf("watermark kind = %q", entry.watermarkKind)
	}
	for _, kinds := range [][2]federationspec.EventKind{
		{federationspec.HubApplicationChangedKind, federationspec.HubApplicationChangedKind},
		{federationspec.HubApplicationChangedKind, "no-such-kind"},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("sharing %v did not panic", kinds)
				}
			}()
			registry.ShareWatermark(kinds[0], kinds[1])
		}()
	}
}
