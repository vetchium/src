package openings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/directory"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/countrytable"
	"backend/internal/db/sqlc"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
	"backend/internal/openingsearch"
	"backend/internal/publicopeningclient"
)

type searchQueries struct {
	sqlc.Querier
	idealJob      pgtype.Text
	idealJobError error
	idealJobReads atomic.Int32
	searches      atomic.Int32
	searched      sqlc.SearchOpeningsParams
}

func (*searchQueries) AuthenticateHubSession(
	context.Context, []byte,
) (sqlc.AuthenticateHubSessionRow, error) {
	return sqlc.AuthenticateHubSessionRow{
		HubUserDid:      pgtype.UUID{Bytes: [16]byte{6: 0x40, 8: 0x80, 15: 1}, Valid: true},
		HubSessionID:    pgtype.UUID{Bytes: [16]byte{6: 0x40, 8: 0x80, 15: 2}, Valid: true},
		AuthenticatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}, nil
}

func (q *searchQueries) GetHubIdealJob(context.Context, pgtype.UUID) (pgtype.Text, error) {
	q.idealJobReads.Add(1)
	return q.idealJob, q.idealJobError
}

func (q *searchQueries) SearchOpenings(
	_ context.Context, params sqlc.SearchOpeningsParams,
) ([]sqlc.SearchOpeningsRow, error) {
	q.searches.Add(1)
	q.searched = params
	return nil, nil
}

func (*searchQueries) SuggestOpeningOrgs(
	context.Context, sqlc.SuggestOpeningOrgsParams,
) ([]sqlc.SuggestOpeningOrgsRow, error) {
	return nil, nil
}

// relay records each relay body and answers an empty page or Org list. It
// answers a problem for the tenant named down.
type relay struct {
	server *httptest.Server
	down   directory.TenantID
	mu     sync.Mutex
	bodies map[directory.TenantID]string
}

func newRelay(t *testing.T) *relay {
	t.Helper()
	r := &relay{bodies: map[directory.TenantID]string{}}
	r.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		data, _ := io.ReadAll(req.Body)
		var request struct {
			TenantID directory.TenantID `json:"tenant_id"`
		}
		_ = json.Unmarshal(data, &request)
		r.mu.Lock()
		r.bodies[request.TenantID] = string(data)
		r.mu.Unlock()
		if request.TenantID == r.down {
			w.Header().Set("Content-Type", problem.MediaType)
			w.WriteHeader(hubproblem.RegionUnavailableError.Status)
			_ = json.NewEncoder(w).Encode(hubproblem.RegionUnavailableError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(req.URL.Path, "/suggest-orgs") {
			_, _ = w.Write([]byte(`{"orgs":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[],"has_more":false}`))
	}))
	t.Cleanup(r.server.Close)
	return r
}

// tenants lists the tenants that the relay was asked for.
func (r *relay) tenants() []directory.TenantID {
	r.mu.Lock()
	defer r.mu.Unlock()
	tenants := []directory.TenantID{}
	for tenant := range r.bodies {
		tenants = append(tenants, tenant)
	}
	slices.Sort(tenants)
	return tenants
}

func callSearch(
	t *testing.T, queries *searchQueries, relay *relay, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	return callHandler(t, Search, queries, relay, body, io.Discard)
}

func callHandler(
	t *testing.T, handler func(*hubruntime.Server) http.HandlerFunc,
	queries *searchQueries, relay *relay, body string, logs io.Writer,
) *httptest.ResponseRecorder {
	t.Helper()
	countries, err := countrytable.Load(filepath.Join(
		"..", "..", "..", "..", "config", "ci", "country-table.json"))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewJSONHandler(logs,
		&slog.HandlerOptions{Level: slog.LevelDebug}))
	s := &hubruntime.Server{
		Runtime:   apiserver.New(nil, log),
		Queries:   queries,
		Countries: countries,
		TenantID:  "sgp",
		OpeningSearch: openingsearch.Searcher{
			Local: openingsearch.Reader{Queries: queries},
			Remote: openingsearch.Relay{Client: publicopeningclient.NewRelay(
				relay.server.URL, "relay-secret", time.Second)},
			Home: "sgp", Tenants: countries.TenantIDs(), Log: log,
		},
	}
	request := httptest.NewRequest(http.MethodPost, "/api/hub/search-openings",
		strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer session-token")
	response := httptest.NewRecorder()
	middleware.HubAuth(s)(handler(s)).ServeHTTP(response, request)
	return response
}

func TestSearchWithoutIdealJobIsRefusedBeforeAnyTenantIsAsked(t *testing.T) {
	t.Parallel()
	queries := &searchQueries{}
	relay := newRelay(t)
	response := callSearch(t, queries, relay, `{"sort":"ideal_job_match"}`)
	var details problem.Details
	if err := json.Unmarshal(response.Body.Bytes(), &details); err != nil ||
		response.Code != http.StatusUnprocessableEntity ||
		details.Type != hubproblem.IdealJobMissingError.Type {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if queries.searches.Load() != 0 || len(relay.tenants()) != 0 {
		t.Fatalf("searched locally %d times, asked %v",
			queries.searches.Load(), relay.tenants())
	}
}

func TestSearchAsksEveryTenantAndNamesNoViewer(t *testing.T) {
	t.Parallel()
	const text = "Go backend engineer"
	saved := pgtype.Text{String: text, Valid: true}
	others := []directory.TenantID{"deu", "ind1", "usa1"}

	queries := &searchQueries{idealJob: saved}
	relay := newRelay(t)
	response := callSearch(t, queries, relay, `{"sort":"ideal_job_match"}`)
	if response.Code != http.StatusOK ||
		queries.searched.IdealJobText != (pgtype.Text{String: text, Valid: true}) ||
		!slices.Equal(relay.tenants(), others) {
		t.Fatalf("status=%d params=%+v asked %v", response.Code, queries.searched, relay.tenants())
	}
	for tenant, body := range relay.bodies {
		var sent map[string]map[string]any
		var request openingsspec.RelaySearchOpeningsRequest
		if json.Unmarshal([]byte(body), &request) != nil ||
			request.Query.IdealJobText == nil || *request.Query.IdealJobText != text {
			t.Fatalf("%s: relay body %s", tenant, body)
		}
		_ = json.Unmarshal([]byte(body), &sent)
		for member := range sent["query"] {
			if !slices.Contains([]string{"sort", "ideal_job_text", "limit"}, member) {
				t.Fatalf("%s: relay body holds %q", tenant, member)
			}
		}
	}

	queries = &searchQueries{idealJob: saved}
	relay = newRelay(t)
	response = callSearch(t, queries, relay, `{}`)
	if response.Code != http.StatusOK || queries.idealJobReads.Load() != 0 ||
		queries.searched.IdealJobText.Valid {
		t.Fatalf("newest: status=%d params=%+v", response.Code, queries.searched)
	}
	for tenant, body := range relay.bodies {
		if strings.Contains(body, "ideal_job_text") {
			t.Fatalf("%s: relay body %s", tenant, body)
		}
	}

	for _, call := range []struct {
		handler func(*hubruntime.Server) http.HandlerFunc
		body    string
	}{
		{Search, `{"scope":"home"}`},
		{SuggestOrgs, `{"query":"ac","scope":"home"}`},
	} {
		relay = newRelay(t)
		response = callHandler(t, call.handler, &searchQueries{}, relay, call.body, io.Discard)
		if response.Code != http.StatusOK || len(relay.tenants()) != 0 {
			t.Fatalf("%s: status=%d asked %v", call.body, response.Code, relay.tenants())
		}
	}
}

func TestSearchAndSuggestNameAMissingLocation(t *testing.T) {
	t.Parallel()
	for _, call := range []struct {
		handler func(*hubruntime.Server) http.HandlerFunc
		body    string
	}{
		{Search, `{}`},
		{SuggestOrgs, `{"query":"ac"}`},
	} {
		relay := newRelay(t)
		relay.down = "usa1"
		response := callHandler(t, call.handler, &searchQueries{}, relay, call.body, io.Discard)
		var answer struct {
			UnavailableLocations []string `json:"unavailable_locations"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil ||
			response.Code != http.StatusOK ||
			len(answer.UnavailableLocations) != 1 ||
			answer.UnavailableLocations[0] == "usa1" {
			t.Fatalf("%s: status=%d body=%s", call.body, response.Code, response.Body.String())
		}
	}
}

func TestSearchIdealJobReadFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		code int
	}{
		{pgx.ErrNoRows, http.StatusUnauthorized},
		{errors.New("database unavailable"), http.StatusInternalServerError},
	} {
		queries := &searchQueries{idealJobError: tc.err}
		response := callSearch(t, queries, newRelay(t), `{"sort":"ideal_job_match"}`)
		if response.Code != tc.code || queries.searches.Load() != 0 {
			t.Fatalf("%v: status=%d body=%s", tc.err, response.Code, response.Body.String())
		}
	}
}

func TestSearchAndSuggestNeverLogTheQueryOrIdealJobText(t *testing.T) {
	t.Parallel()
	const keyword, text = "zebrakeyword", "zebrafinch"
	var logs bytes.Buffer
	saved := pgtype.Text{String: text, Valid: true}
	for _, call := range []struct {
		handler func(*hubruntime.Server) http.HandlerFunc
		queries *searchQueries
		body    string
		status  int
	}{
		{Search, &searchQueries{idealJob: saved},
			`{"keyword":"` + keyword + `","sort":"ideal_job_match"}`, http.StatusOK},
		{Search, &searchQueries{},
			`{"keyword":"` + keyword + `","pagination_key":"` + keyword + `"}`, http.StatusBadRequest},
		{Search, &searchQueries{idealJob: saved, idealJobError: errors.New("database unavailable")},
			`{"keyword":"` + keyword + `","sort":"ideal_job_match"}`, http.StatusInternalServerError},
		{SuggestOrgs, &searchQueries{}, `{"query":"` + keyword + `"}`, http.StatusOK},
	} {
		relay := newRelay(t)
		relay.down = "usa1"
		response := callHandler(t, call.handler, call.queries, relay, call.body, &logs)
		if response.Code != call.status {
			t.Fatalf("%s: status=%d body=%s", call.body, response.Code, response.Body.String())
		}
	}
	if logs.Len() == 0 || strings.Contains(logs.String(), keyword) ||
		strings.Contains(logs.String(), text) {
		t.Fatalf("logs hold the query or the ideal-job text, or nothing at all: %s", logs.String())
	}
}
