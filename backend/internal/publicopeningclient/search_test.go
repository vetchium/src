package publicopeningclient

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vetchium/src/typespec/hub"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/problem"
)

const searchOrg = `{"domain":"example.com","display_name":"Example","country":"SG"}`

// searchItem is a result between tenants with rank 0 and no matched tag.
func searchItem(org, opening string) string {
	return `{"org":` + org + `,"opening":` + opening + `,"rank":0,"matched_tags":0}`
}

// searchOpening is published earlier for a lower number, so a list in falling
// number order is a list in search order.
func searchOpening(number int, extra string) string {
	return fmt.Sprintf(`{"opening_number":%d,"title":"Engineer",`+
		`"employing_country":"SG","work_arrangement":"hybrid",`+
		`"employment_type":"full_time",`+
		`"first_published_at":"2026-10-10T01:00:%02dZ","tags":[]%s}`, number, number, extra)
}

func page(hasMore bool, items ...string) string {
	return fmt.Sprintf(`{"results":[%s],"has_more":%t}`, strings.Join(items, ","), hasMore)
}

func TestPeerSearchEndpointNamesTheTenantServer(t *testing.T) {
	client := NewPeer(&tls.Config{MinVersion: tls.VersionTLS13}, time.Second)
	for path, want := range map[string]string{
		"opening-search/search":       "https://usa1.mesh.vetchium.com:8443/api/mesh/opening-search/search",
		"opening-search/suggest-orgs": "https://usa1.mesh.vetchium.com:8443/api/mesh/opening-search/suggest-orgs",
	} {
		endpoint, tlsConfig, err := client.peerEndpoint("usa1", path)
		if err != nil || endpoint != want || tlsConfig.ServerName != "usa1.mesh.vetchium.com" {
			t.Fatalf("%s: endpoint %q, server name %q, %v", path, endpoint, tlsConfig.ServerName, err)
		}
	}
	if client.baseTLS.ServerName != "" {
		t.Fatal("peer endpoint changed the shared TLS configuration")
	}
	if _, err := NewPeer(nil, time.Second).PeerSearch(context.Background(), "usa1",
		openingsspec.OpeningSearchQuery{}); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("peer without TLS error = %v", err)
	}
}

func answering(t *testing.T, path string, response *atomic.Value, sent *atomic.Value) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if r.URL.Path != path || r.Header.Get("Authorization") != "Bearer secret" ||
			json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Errorf("request = %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		if sent != nil {
			sent.Store(body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response.Load().(string)))
	}))
	t.Cleanup(server.Close)
	return NewRelay(server.URL, "secret", time.Second)
}

func TestRelaySearchSendsOnlyTheQueryAndValidatesTheResponse(t *testing.T) {
	var response, sent atomic.Value
	client := answering(t, "/mesh/opening-search/search", &response, &sent)
	limit := openingsspec.OpeningSearchPageSize(2)
	domain := orgs.OrgDomain("example.com")
	query := openingsspec.OpeningSearchQuery{OpeningSearchFilters: openingsspec.OpeningSearchFilters{
		Limit: &limit, OrgDomain: &domain,
	}}
	first := searchItem(searchOrg, searchOpening(3, ""))
	second := searchItem(searchOrg, searchOpening(2,
		`,"salary":{"currency":"SGD","min":1,"max":2,"period":"month"}`))

	response.Store(page(true, first, second))
	outcome, err := client.RelaySearch(context.Background(), "usa1", query)
	if err != nil || outcome.Result == nil || len(outcome.Result.Results) != 2 ||
		outcome.Result.Results[1].Opening.Salary == nil || !outcome.Result.HasMore {
		t.Fatalf("search = %+v, %v", outcome, err)
	}
	body := sent.Load().(map[string]json.RawMessage)
	if len(body) != 2 || body["tenant_id"] == nil || body["query"] == nil {
		t.Fatalf("relay request = %s", body)
	}

	after := outcome.Result.Results[0].Position()
	resumed := query
	resumed.After = &after
	response.Store(page(false, second))
	if _, err := client.RelaySearch(context.Background(), "usa1", resumed); err != nil {
		t.Fatalf("results after the position: %v", err)
	}
	for name, body := range map[string]string{
		"not after the position": page(false, first),
		"before the position":    page(false, searchItem(searchOrg, searchOpening(4, ""))),
	} {
		response.Store(body)
		if _, err := client.RelaySearch(context.Background(), "usa1", resumed); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("%s: error = %v", name, err)
		}
	}

	otherOrg := strings.Replace(searchOrg, "example.com", "other.example", 1)
	item := func(org, opening string) string { return page(false, searchItem(org, opening)) }
	for name, body := range map[string]string{
		"null list":          `{"results":null,"has_more":false}`,
		"over the limit":     page(false, first, second, searchItem(searchOrg, searchOpening(1, ""))),
		"out of order":       page(false, second, first),
		"twice":              page(false, first, first),
		"more but not full":  page(true, first),
		"other Org":          item(otherOrg, searchOpening(1, "")),
		"bad Org":            item(`{"domain":"x","display_name":"X","country":"SG"}`, searchOpening(1, "")),
		"missing tags":       item(searchOrg, strings.Replace(searchOpening(1, ""), `,"tags":[]`, "", 1)),
		"bad number":         item(searchOrg, searchOpening(0, "")),
		"private field":      item(searchOrg, searchOpening(1, `,"internal_notes":"x"`)),
		"private Org":        item(strings.Replace(searchOrg, "}", `,"org_did":"x"}`, 1), searchOpening(1, "")),
		"bad salary":         item(searchOrg, searchOpening(1, `,"salary":{"currency":"??","min":1,"max":2,"period":"month"}`)),
		"negative rank":      page(false, strings.Replace(first, `"rank":0`, `"rank":-1`, 1)),
		"too many tags":      page(false, strings.Replace(first, `"matched_tags":0`, `"matched_tags":6`, 1)),
		"browser's response": `{"openings":[],"unavailable_locations":[]}`,
		"extra top level":    `{"results":[],"has_more":false,"viewer":"x"}`,
	} {
		response.Store(body)
		if _, err := client.RelaySearch(context.Background(), "usa1", query); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("%s: error = %v", name, err)
		}
	}
}

// Another tenant's clock can be a little ahead. A publication further in the
// future would sort before every real Opening.
func TestRelaySearchRefusesAPublicationInTheFuture(t *testing.T) {
	var response atomic.Value
	client := answering(t, "/mesh/opening-search/search", &response, nil)
	published := func(ahead time.Duration) string {
		return page(false, searchItem(searchOrg, strings.Replace(
			searchOpening(1, ""), "2026-10-10T01:00:01Z",
			time.Now().Add(ahead).UTC().Format(time.RFC3339), 1)))
	}
	response.Store(published(time.Minute))
	outcome, err := client.RelaySearch(context.Background(), "usa1",
		openingsspec.OpeningSearchQuery{})
	if err != nil || outcome.Result == nil || len(outcome.Result.Results) != 1 {
		t.Fatalf("a small clock difference = %+v, %v", outcome, err)
	}
	response.Store(published(time.Hour))
	if _, err := client.RelaySearch(context.Background(), "usa1",
		openingsspec.OpeningSearchQuery{}); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("an hour ahead: error = %v", err)
	}
}

func TestRelaySuggestOrgsBoundsAndOrdersTheList(t *testing.T) {
	var response atomic.Value
	client := answering(t, "/mesh/opening-search/suggest-orgs", &response, nil)
	query := openingsspec.SuggestOpeningOrgsQuery{Query: "ex"}
	suggestion := func(sortName string) string {
		return `{"org":` + searchOrg + `,"sort_name":"` + sortName + `"}`
	}
	list := func(names ...string) string {
		items := make([]string, len(names))
		for i, name := range names {
			items[i] = suggestion(name)
		}
		return `{"orgs":[` + strings.Join(items, ",") + `]}`
	}
	ten := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	response.Store(list(ten...))
	outcome, err := client.RelaySuggestOrgs(context.Background(), "usa1", query)
	if err != nil || outcome.Result == nil ||
		len(outcome.Result.Orgs) != openingsspec.MaxOpeningOrgSuggestions {
		t.Fatalf("suggestions = %+v, %v", outcome, err)
	}
	for name, body := range map[string]string{
		"too many":     list(append(ten, "k")...),
		"out of order": list("b", "a"),
		"twice":        list("a", "a"),
		"no sort name": list(""),
		"null list":    `{"orgs":null}`,
		"bad Org":      `{"orgs":[{"org":{"domain":"example.com","display_name":"","country":"SG"},"sort_name":"a"}]}`,
	} {
		response.Store(body)
		if _, err := client.RelaySuggestOrgs(context.Background(), "usa1", query); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("%s: error = %v", name, err)
		}
	}
}

func TestRelaySearchPassesProblemsThrough(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", problem.MediaType)
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(problem.InternalServerError)
	}))
	defer server.Close()
	client := NewRelay(server.URL, "secret", time.Second)
	outcome, err := client.RelaySearch(context.Background(), "usa1", openingsspec.OpeningSearchQuery{})
	if err != nil || outcome.Result != nil || outcome.Problem == nil ||
		outcome.Problem.Type != problem.InternalServerError.Type {
		t.Fatalf("search problem = %+v, %v", outcome, err)
	}
	suggest, err := client.RelaySuggestOrgs(context.Background(), "usa1",
		openingsspec.SuggestOpeningOrgsQuery{Query: "ex"})
	if err != nil || suggest.Problem == nil {
		t.Fatalf("suggest problem = %+v, %v", suggest, err)
	}
}

func TestRelaySearchSendsIdealJobTextOnlyWithTheMatchSort(t *testing.T) {
	var response, sent atomic.Value
	response.Store(page(false))
	client := answering(t, "/mesh/opening-search/search", &response, &sent)
	text := hub.IdealJob("Go backend")
	for _, tc := range []struct {
		name  string
		query openingsspec.OpeningSearchQuery
		want  string
	}{
		{"match", openingsspec.OpeningSearchQuery{
			Sort: new(openingsspec.SortIdealJobMatch), IdealJobText: &text,
		}, `"Go backend"`},
		{"newest", openingsspec.OpeningSearchQuery{Sort: new(openingsspec.SortNewest)}, ""},
		{"default", openingsspec.OpeningSearchQuery{}, ""},
	} {
		if _, err := client.RelaySearch(context.Background(), "usa1", tc.query); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var query map[string]json.RawMessage
		body := sent.Load().(map[string]json.RawMessage)
		if err := json.Unmarshal(body["query"], &query); err != nil {
			t.Fatal(err)
		}
		if got := string(query["ideal_job_text"]); got != tc.want {
			t.Fatalf("%s: sent ideal_job_text %q, want %q", tc.name, got, tc.want)
		}
	}
}
