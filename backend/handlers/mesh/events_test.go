package mesh

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"backend/internal/directoryclient/directorytest"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/apiserver"
	"backend/internal/directoryclient"
	"backend/internal/federation/events"
	"backend/internal/meshapi"
	"backend/internal/shardtest"
)

const (
	didUSA  = "018f7e32-7b5a-7d31-8fd0-aaaaaaaaaa01"
	didDEU  = "018f7e32-7b5a-7d31-8fd0-aaaaaaaaaa02"
	didNone = "018f7e32-7b5a-7d31-8fd0-aaaaaaaaaa03"
)

// testEvent is the nth event for a destination principal, as the workers relay
// it.
func testEvent(n int, did string) federationspec.RelayEventRequest {
	return federationspec.RelayEventRequest{
		EventEnvelope: federationspec.EventEnvelope{
			EventID:                  federationspec.EventID(fmt.Sprintf("f4847331-5a4f-4eae-a5f4-cc131b0c%04x", n)),
			Kind:                     "test-event",
			SourceCountryShardID:     101,
			DestinationPrincipalType: directoryspec.PrincipalOrg,
			DestinationPrincipalDID:  directoryspec.PrincipalDID(did),
			AggregateType:            "test_aggregate", AggregateID: fmt.Sprintf("aggregate-%d", n),
			AggregateVersion: 2, Payload: json.RawMessage(`{"value":1}`),
		},
	}
}

func eventsBody(requests ...federationspec.RelayEventRequest) string {
	encoded, _ := json.Marshal(federationspec.RelayEventsRequest{Events: requests})
	return string(encoded)
}

// eventCoordinator homes each known principal and counts every lookup.
func eventCoordinator(
	t *testing.T, homes map[string]string,
) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(directorytest.Handler(
		func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			var request directoryspec.ResolvePrincipalRequest
			if json.NewDecoder(r.Body).Decode(&request) != nil {
				t.Error("coordinator request is not JSON")
			}
			home, ok := homes[string(request.PrincipalDID)]
			if !ok {
				w.Header().Set("Content-Type", problem.MediaType)
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(
					coordinatorproblem.DirectoryEntryNotFoundError,
				)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(directoryspec.ResolvePrincipalResponse{
				PrincipalType:       request.PrincipalType,
				PrincipalDID:        request.PrincipalDID,
				CountryShardID:      directorytest.ShardOf(directoryspec.TenantID(home)),
				CountryShardVersion: 1,
			})
		},
	))
	t.Cleanup(server.Close)
	return server, &calls
}

// eventPeersStub answers every event of a call with answer and records each
// call's tenant and size.
type eventPeersStub struct {
	mu      sync.Mutex
	answer  func(tenant directoryspec.TenantID, request federationspec.DeliverEventRequest) (events.Delivery, error)
	err     map[directoryspec.TenantID]error
	calls   map[directoryspec.TenantID]int
	batches map[directoryspec.TenantID][]federationspec.DeliverEventRequest
}

func (p *eventPeersStub) DeliverBatch(
	_ context.Context, tenant directoryspec.TenantID,
	requests []federationspec.DeliverEventRequest,
) ([]events.Delivery, error) {
	p.mu.Lock()
	if p.calls == nil {
		p.calls = map[directoryspec.TenantID]int{}
		p.batches = map[directoryspec.TenantID][]federationspec.DeliverEventRequest{}
	}
	p.calls[tenant]++
	p.batches[tenant] = append(p.batches[tenant], requests...)
	p.mu.Unlock()
	if err := p.err[tenant]; err != nil {
		return nil, err
	}
	deliveries := make([]events.Delivery, len(requests))
	for i, request := range requests {
		delivery, err := p.answer(tenant, request)
		if err != nil {
			return nil, err
		}
		deliveries[i] = delivery
	}
	return deliveries, nil
}

func eventRelayServer(
	coordinatorURL string, peers meshapi.EventPeers,
) *meshapi.Server {
	return &meshapi.Server{
		Runtime: apiserver.New(
			nil, slog.New(slog.NewTextHandler(io.Discard, nil)),
		),
		TenantID:   "sgp",
		Credential: testCredential,
		Directory: directoryclient.New(
			coordinatorURL, "/directory", "", time.Second,
		),
		EventPeers: peers,
		Shards:     shardtest.Holders{},
	}
}

func eventRelayCall(
	s *meshapi.Server, body string, credential string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(
		http.MethodPost, "/mesh/events/deliver-batch", strings.NewReader(body),
	)
	request.Header.Set("Content-Type", "application/json")
	if credential != "" {
		request.Header.Set("Authorization", "Bearer "+credential)
	}
	recorder := httptest.NewRecorder()
	RelayDeliverEvents(s)(recorder, request)
	return recorder
}

func eventResults(
	t *testing.T, recorder *httptest.ResponseRecorder,
) []federationspec.EventDeliveryResult {
	t.Helper()
	if recorder.Code != http.StatusOK ||
		recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d, headers = %v, body = %s",
			recorder.Code, recorder.Header(), recorder.Body)
	}
	var response federationspec.DeliverEventsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("body %q: %v", recorder.Body, err)
	}
	return response.Results
}

func TestRelayDeliverEventsGroupsByHomeTenantAndResolvesEachPrincipalOnce(t *testing.T) {
	t.Parallel()
	coordinator, lookups := eventCoordinator(t, map[string]string{
		didUSA: "usa1", didDEU: "deu",
	})
	peers := &eventPeersStub{answer: func(
		_ directoryspec.TenantID, _ federationspec.DeliverEventRequest,
	) (events.Delivery, error) {
		return events.Delivery{Outcome: federationspec.EventApplied}, nil
	}}
	requests := []federationspec.RelayEventRequest{
		testEvent(1, didUSA), testEvent(2, didDEU), testEvent(3, didUSA),
		testEvent(4, didNone), testEvent(5, didUSA),
	}
	recorder := eventRelayCall(
		eventRelayServer(coordinator.URL, peers), eventsBody(requests...),
		testCredential,
	)
	results := eventResults(t, recorder)
	if len(results) != 5 {
		t.Fatalf("results = %+v", results)
	}
	for i, result := range results {
		if result.EventID != requests[i].EventID {
			t.Fatalf("result %d answers %s", i, result.EventID)
		}
		want := federationspec.EventApplied
		if i == 3 {
			want = ""
		}
		if result.Outcome != want || (i == 3) != (result.Problem != nil) {
			t.Fatalf("result %d = %+v", i, result)
		}
	}
	if results[3].Problem.Type != federationproblem.DestinationNotFoundError.Type {
		t.Fatalf("unknown destination = %+v", results[3].Problem)
	}
	if lookups.Load() != 3 {
		t.Fatalf("directory lookups = %d, want one for each of 3 principals", lookups.Load())
	}
	if peers.calls["usa1"] != 1 || len(peers.batches["usa1"]) != 3 ||
		peers.calls["deu"] != 1 || len(peers.batches["deu"]) != 1 ||
		peers.batches["usa1"][0].EventID != requests[0].EventID ||
		peers.batches["usa1"][2].EventID != requests[4].EventID {
		t.Fatalf("peer calls = %v, batches = %v", peers.calls, peers.batches)
	}
	// The relay adds the number the directory gives each destination.
	if got := peers.batches["usa1"][0].DestinationCountryShardID; got != directorytest.ShardOf("usa1") {
		t.Fatalf("destination number = %d", got)
	}
}

// newerTable is a copy that gives number to old until it is loaded again.
type newerTable struct {
	number    directoryspec.CountryShardID
	old, new  directoryspec.TenantID
	refreshes atomic.Int32
}

func (t *newerTable) Refresh(context.Context) error {
	t.refreshes.Add(1)
	return nil
}

func (t *newerTable) Tenant(
	number directoryspec.CountryShardID,
) (directoryspec.TenantID, bool) {
	if number != t.number {
		return "", false
	}
	if t.refreshes.Load() == 0 {
		return t.old, true
	}
	return t.new, true
}

// Two events that a destination refuses as misdirected share one reload of the
// table and are sent once more; the others are sent once.
func TestRelayDeliverEventsRepeatsMisdirectedEventsOnce(t *testing.T) {
	t.Parallel()
	coordinator, _ := eventCoordinator(t, map[string]string{didDEU: "deu"})
	misdirected := federationproblem.DestinationMisdirectedError
	peers := &eventPeersStub{answer: func(
		tenant directoryspec.TenantID, _ federationspec.DeliverEventRequest,
	) (events.Delivery, error) {
		if tenant == "usa1" {
			return events.Delivery{Problem: &misdirected}, nil
		}
		return events.Delivery{Outcome: federationspec.EventApplied}, nil
	}}
	toNumber := func(n int) federationspec.RelayEventRequest {
		request := testEvent(n, didUSA)
		request.DestinationPrincipalType, request.DestinationPrincipalDID = "", ""
		number := directoryspec.CountryShardID(105)
		request.DestinationCountryShardID = &number
		return request
	}
	table := &newerTable{number: 105, old: "usa1", new: "ind1"}
	server := eventRelayServer(coordinator.URL, peers)
	server.Shards = table
	results := eventResults(t, eventRelayCall(server,
		eventsBody(toNumber(1), testEvent(2, didDEU), toNumber(3)),
		testCredential,
	))
	for i, result := range results {
		if result.Outcome != federationspec.EventApplied || result.Problem != nil {
			t.Fatalf("result %d = %+v", i, result)
		}
	}
	if table.refreshes.Load() != 1 || peers.calls["usa1"] != 1 ||
		peers.calls["ind1"] != 1 || peers.calls["deu"] != 1 ||
		len(peers.batches["ind1"]) != 2 {
		t.Fatalf("refreshes = %d, calls = %v", table.refreshes.Load(), peers.calls)
	}

	// A destination that still refuses is reported after the one repeat.
	table = &newerTable{number: 105, old: "usa1", new: "usa1"}
	peers.calls, peers.batches = nil, nil
	server.Shards = table
	results = eventResults(t, eventRelayCall(
		server, eventsBody(toNumber(1)), testCredential,
	))
	if results[0].Problem == nil || results[0].Problem.Type != misdirected.Type ||
		peers.calls["usa1"] != 2 || table.refreshes.Load() != 1 {
		t.Fatalf("results = %+v, calls = %v", results, peers.calls)
	}
}

// A number that no tenant holds is left for a retry, and reaches no peer.
func TestRelayDeliverEventsSendsANumberDestinationWithoutADirectoryLookup(t *testing.T) {
	t.Parallel()
	coordinator, lookups := eventCoordinator(t, map[string]string{didUSA: "usa1"})
	peers := &eventPeersStub{answer: func(
		_ directoryspec.TenantID, _ federationspec.DeliverEventRequest,
	) (events.Delivery, error) {
		return events.Delivery{Outcome: federationspec.EventApplied}, nil
	}}
	toNumber := func(n int, number int32) federationspec.RelayEventRequest {
		request := testEvent(n, didUSA)
		request.DestinationPrincipalType, request.DestinationPrincipalDID = "", ""
		id := directoryspec.CountryShardID(number)
		request.DestinationCountryShardID = &id
		return request
	}
	requests := []federationspec.RelayEventRequest{
		toNumber(1, 101), testEvent(2, didUSA), toNumber(3, 101),
		toNumber(4, 102), toNumber(5, 199),
	}
	server := eventRelayServer(coordinator.URL, peers)
	server.Shards = shardtest.Holders{101: "deu", 102: "usa1"}
	results := eventResults(t, eventRelayCall(
		server, eventsBody(requests...), testCredential,
	))
	for i, result := range results[:4] {
		if result.EventID != requests[i].EventID ||
			result.Outcome != federationspec.EventApplied {
			t.Fatalf("result %d = %+v", i, result)
		}
	}
	if results[4].Outcome != "" || results[4].Problem == nil {
		t.Fatalf("unknown number = %+v", results[4])
	}
	if lookups.Load() != 1 {
		t.Fatalf("directory lookups = %d, want 1 for the one principal", lookups.Load())
	}
	if len(peers.batches["deu"]) != 2 || len(peers.batches["usa1"]) != 2 ||
		peers.calls["deu"] != 1 || peers.calls["usa1"] != 1 {
		t.Fatalf("peer calls = %v, batches = %v", peers.calls, peers.batches)
	}
}

func TestRelayDeliverEventsClassifiesEachPeerAnswer(t *testing.T) {
	t.Parallel()
	coordinator, _ := eventCoordinator(t, map[string]string{didUSA: "usa1"})
	conflict := federationproblem.EventConflictError
	forged := federationproblem.EventOriginMismatchError
	misdirected := federationproblem.DestinationMisdirectedError
	validation := problem.ValidationFailedError
	validation.Fields = []string{"kind"}
	teapot := problem.Details{Type: "x/other", Status: 418}
	answers := []events.Delivery{
		{Outcome: federationspec.EventDuplicate},
		{Problem: &conflict}, {Problem: &forged}, {Problem: &misdirected},
		{Problem: &validation}, {Problem: &teapot},
	}
	var requests []federationspec.RelayEventRequest
	for i := range answers {
		requests = append(requests, testEvent(i+1, didUSA))
	}
	peers := &eventPeersStub{answer: func(
		_ directoryspec.TenantID, request federationspec.DeliverEventRequest,
	) (events.Delivery, error) {
		for i := range requests {
			if requests[i].EventID == request.EventID {
				return answers[i], nil
			}
		}
		return events.Delivery{}, fmt.Errorf("unknown event")
	}}
	results := eventResults(t, eventRelayCall(
		eventRelayServer(coordinator.URL, peers), eventsBody(requests...),
		testCredential,
	))
	wantTypes := []string{
		"", conflict.Type, forged.Type, misdirected.Type, validation.Type,
		federationproblem.EventUndeliveredError.Type,
	}
	for i, result := range results {
		if wantTypes[i] == "" {
			if result.Outcome != federationspec.EventDuplicate || result.Problem != nil {
				t.Errorf("result %d = %+v", i, result)
			}
			continue
		}
		if result.Problem == nil || result.Problem.Type != wantTypes[i] ||
			result.Outcome != "" {
			t.Errorf("result %d = %+v", i, result)
		}
	}
	if fields := results[4].Problem.Fields; len(fields) != 1 || fields[0] != "kind" {
		t.Fatalf("validation fields lost: %+v", results[4].Problem)
	}
}

func TestRelayDeliverEventsOneUnreachablePeerLeavesOnlyItsEventsUndelivered(t *testing.T) {
	t.Parallel()
	coordinator, _ := eventCoordinator(t, map[string]string{
		didUSA: "usa1", didDEU: "deu",
	})
	peers := &eventPeersStub{
		err: map[directoryspec.TenantID]error{"usa1": io.ErrUnexpectedEOF},
		answer: func(
			directoryspec.TenantID, federationspec.DeliverEventRequest,
		) (events.Delivery, error) {
			return events.Delivery{Outcome: federationspec.EventApplied}, nil
		},
	}
	results := eventResults(t, eventRelayCall(
		eventRelayServer(coordinator.URL, peers),
		eventsBody(testEvent(1, didUSA), testEvent(2, didDEU), testEvent(3, didUSA)),
		testCredential,
	))
	for i, wantUndelivered := range []bool{true, false, true} {
		undelivered := results[i].Problem != nil &&
			results[i].Problem.Type == federationproblem.EventUndeliveredError.Type
		if undelivered != wantUndelivered ||
			(!wantUndelivered && results[i].Outcome != federationspec.EventApplied) {
			t.Fatalf("result %d = %+v", i, results[i])
		}
	}
}

func TestRelayDeliverEventsDirectoryOutageLeavesEveryEventUndelivered(t *testing.T) {
	t.Parallel()
	coordinator, _ := eventCoordinator(t, nil)
	coordinator.Close()
	peers := &eventPeersStub{}
	results := eventResults(t, eventRelayCall(
		eventRelayServer(coordinator.URL, peers),
		eventsBody(testEvent(1, didUSA), testEvent(2, didDEU)), testCredential,
	))
	for i, result := range results {
		if result.Problem == nil ||
			result.Problem.Type != federationproblem.EventUndeliveredError.Type {
			t.Fatalf("result %d = %+v", i, result)
		}
	}
	if len(peers.calls) != 0 {
		t.Fatal("an unrouted event reached a peer")
	}
}

func TestRelayDeliverEventsRefusesBeforeRouting(t *testing.T) {
	t.Parallel()
	coordinator, lookups := eventCoordinator(t, map[string]string{didUSA: "usa1"})
	peers := &eventPeersStub{}
	s := eventRelayServer(coordinator.URL, peers)
	var oversized []federationspec.RelayEventRequest
	for i := range federationspec.MaxDeliverEvents + 1 {
		oversized = append(oversized, testEvent(i+1, didUSA))
	}
	invalid := testEvent(1, didUSA)
	invalid.AggregateVersion = 0
	for _, test := range []struct {
		name       string
		body       string
		credential string
		status     int
		problem    string
		fields     string
	}{
		{
			name: "missing credential", body: eventsBody(testEvent(1, didUSA)),
			status:  401,
			problem: coordinatorproblem.MeshRelayAuthenticationRequiredError.Type,
		},
		{
			name: "wrong credential", body: eventsBody(testEvent(1, didUSA)),
			credential: "wrong", status: 401,
			problem: coordinatorproblem.MeshRelayAuthenticationRequiredError.Type,
		},
		{
			name: "malformed", body: `{`, credential: testCredential,
			status: 400, problem: problem.InvalidJSONError.Type,
		},
		{
			name: "no events", body: `{"events":[]}`, credential: testCredential,
			status: 400, problem: problem.ValidationFailedError.Type,
			fields: `"events"`,
		},
		{
			name: "more than 100 events", body: eventsBody(oversized...),
			credential: testCredential, status: 400,
			problem: problem.ValidationFailedError.Type, fields: `"events"`,
		},
		{
			name: "invalid event", body: eventsBody(testEvent(1, didUSA), invalid),
			credential: testCredential, status: 400,
			problem: problem.ValidationFailedError.Type,
			fields:  `"events[1].aggregate_version"`,
		},
	} {
		recorder := eventRelayCall(s, test.body, test.credential)
		if recorder.Code != test.status || problemType(t, recorder) != test.problem ||
			!strings.Contains(recorder.Body.String(), test.fields) {
			t.Errorf("%s: %d %s", test.name, recorder.Code, recorder.Body)
		}
	}
	if len(peers.calls) != 0 || lookups.Load() != 0 {
		t.Fatal("a refused batch was routed")
	}
}

func TestPeerDeliverEventsRequiresTenantIdentity(t *testing.T) {
	t.Parallel()
	s := eventRelayServer("http://127.0.0.1:1", &eventPeersStub{})
	request := httptest.NewRequest(http.MethodPost,
		"/api/mesh/events/deliver-batch",
		strings.NewReader(eventsBody(testEvent(1, didUSA))))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	PeerDeliverEvents(s)(recorder, request)
	if recorder.Code != 401 ||
		recorder.Header().Get("WWW-Authenticate") != `MutualTLS realm="mesh-api"` ||
		problemType(t, recorder) !=
			coordinatorproblem.MeshPeerAuthenticationRequiredError.Type {
		t.Fatalf("status = %d, headers = %v, body = %s",
			recorder.Code, recorder.Header(), recorder.Body)
	}
}
