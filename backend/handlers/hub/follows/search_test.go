package follows

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	followsspec "github.com/vetchium/src/typespec/hub/follows"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/countrytable"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
	"backend/internal/profileclient"
)

const (
	didA = "01987aef-1234-7abc-8abc-123456789abc"
	didB = "01987aef-1234-7abc-8abc-123456789abd"
)

type searchQueries struct {
	sqlc.Querier
	states []sqlc.GetHubRelationshipStatesByDIDsRow
}

func (searchQueries) GetHubProfileViewer(context.Context, pgtype.UUID) (string, error) {
	return "abcde000-123456789ab", nil
}

func (q searchQueries) GetHubRelationshipStatesByDIDs(
	context.Context, sqlc.GetHubRelationshipStatesByDIDsParams,
) ([]sqlc.GetHubRelationshipStatesByDIDsRow, error) {
	return q.states, nil
}

func searchServer(relay string, queries sqlc.Querier) *hubruntime.Server {
	return &hubruntime.Server{
		Runtime:  apiserver.New(nil, slog.New(slog.NewTextHandler(io.Discard, nil))),
		TenantID: "sgp",
		Countries: &countrytable.Table{
			DefaultTenant: "sgp",
			Tenants: []countrytable.Tenant{
				{TenantID: "sgp", HostingCountry: "SG"},
				{TenantID: "usa1", HostingCountry: "US"},
			},
		},
		Profiles: profileclient.NewRelay(relay, "credential", 2*time.Second),
		Queries:  queries,
	}
}

func search(t *testing.T, s *hubruntime.Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/hub/users/search",
		strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	SearchUsers(s).ServeHTTP(response, request)
	return response
}

func TestSearchRefusesARegionOutsideTheCatalog(t *testing.T) {
	t.Parallel()
	response := search(t, searchServer("http://127.0.0.1:1", nil),
		`{"region":"mars","query":"ann"}`)
	var body problem.Details
	if response.Code != http.StatusBadRequest ||
		json.Unmarshal(response.Body.Bytes(), &body) != nil ||
		body.Type != problem.ValidationFailedError.Type ||
		!strings.Contains(response.Body.String(), `"region"`) {
		t.Fatalf("%d %s", response.Code, response.Body.String())
	}
}

func TestSearchAnswersUnavailableWhenTheRelayFails(t *testing.T) {
	t.Parallel()
	for name, handler := range map[string]http.HandlerFunc{
		"relay problem": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(hubproblem.HubUserSearchUnavailableError)
		},
		"unusable answer": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"users":null,"has_more":false}`))
		},
		"too many users": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"users":[` + peerUser(didA, "abcde001-123456789ab") +
				`,` + peerUser(didB, "abcde002-123456789ab") + `],"has_more":false}`))
		},
	} {
		relay := httptest.NewServer(handler)
		response := search(t, searchServer(relay.URL, searchQueries{}),
			`{"region":"usa1","query":"ann","limit":1}`)
		relay.Close()
		var body problem.Details
		if response.Code != http.StatusServiceUnavailable ||
			json.Unmarshal(response.Body.Bytes(), &body) != nil ||
			body.Type != hubproblem.HubUserSearchUnavailableError.Type {
			t.Errorf("%s: %d %s", name, response.Code, response.Body.String())
		}
	}
}

func TestSearchAnswersUnavailableWhenTheRelayTimesOutOrRefuses(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release
	}))
	defer slow.Close()
	defer close(release)
	closed := httptest.NewServer(http.NotFoundHandler())
	refused := closed.URL
	closed.Close()
	for name, url := range map[string]string{
		"deadline":           slow.URL,
		"connection refused": refused,
	} {
		s := searchServer(url, searchQueries{})
		s.Profiles = profileclient.NewRelay(url, "credential", 100*time.Millisecond)
		response := search(t, s, `{"region":"usa1","query":"ann","limit":1}`)
		var body problem.Details
		if response.Code != http.StatusServiceUnavailable ||
			json.Unmarshal(response.Body.Bytes(), &body) != nil ||
			body.Type != hubproblem.HubUserSearchUnavailableError.Type {
			t.Errorf("%s: %d %s", name, response.Code, response.Body.String())
		}
	}
}

func peerUser(did, handle string) string {
	return `{"hub_user_did":"` + did + `","handle":"` + handle +
		`","display_name":"Ann","position":{"prefix_rank":0,"sort_name":"ann","handle":"` +
		handle + `"}}`
}

func TestSearchAnswersARemoteRegionWithRelationshipsAndNoDID(t *testing.T) {
	t.Parallel()
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request followsspec.RelaySearchUsersRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil ||
			request.Tenant != "usa1" || request.Search.Query != "ann" ||
			request.Search.Limit != 1 || request.Search.ViewerHandle == "" ||
			r.Header.Get("Authorization") != "Bearer credential" {
			http.Error(w, "bad relay request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"users":[` + peerUser(didA, "abcde001-123456789ab") +
			`],"has_more":true}`))
	}))
	defer relay.Close()
	didUUID, err := dbvalue.ParseUUID(didA)
	if err != nil {
		t.Fatal(err)
	}
	s := searchServer(relay.URL, searchQueries{states: []sqlc.GetHubRelationshipStatesByDIDsRow{{
		RemoteHubUserDid: didUUID, FollowState: sqlc.VetchiumHubFollowStateFollowing,
		Muted: true, BlockedByThem: true,
	}}})
	response := search(t, s, `{"region":"usa1","query":" ann ","limit":1}`)
	if response.Code != http.StatusOK {
		t.Fatalf("%d %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), didA) ||
		strings.Contains(response.Body.String(), "hub_user_did") {
		t.Fatalf("the response carries a DID: %s", response.Body.String())
	}
	var body followsspec.SearchUsersResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Users) != 1 || body.NextPaginationKey == nil {
		t.Fatalf("%+v", body)
	}
	state := body.Users[0].Relationship
	if state.Follow != "following" || state.Blocked || !state.Muted || !state.BlockedByThem {
		t.Fatalf("relationship %+v", state)
	}

	// The key it returned is accepted for the same search and refused for
	// another query.
	again := search(t, s, `{"region":"usa1","query":"ann","limit":1,"pagination_key":"`+
		string(*body.NextPaginationKey)+`"}`)
	if again.Code != http.StatusOK {
		t.Fatalf("same search: %d %s", again.Code, again.Body.String())
	}
	other := search(t, s, `{"region":"usa1","query":"bob","limit":1,"pagination_key":"`+
		string(*body.NextPaginationKey)+`"}`)
	if other.Code != http.StatusBadRequest ||
		!strings.Contains(other.Body.String(), problem.InvalidPaginationKeyError.Type) {
		t.Fatalf("other query: %d %s", other.Code, other.Body.String())
	}
}
