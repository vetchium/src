package openingsearch

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/hub"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
)

type result = openingsspec.TenantOpeningSearchResult

func item(rank float32, matched int32, at time.Time, domain string, number int32) result {
	r := result{Rank: rank, MatchedTags: matched}
	r.Org.Domain = position(rank, matched, at, domain, number).Domain
	r.Org.DisplayName = "Org"
	r.Org.Country = "SG"
	r.Opening = openingsspec.PublicOpeningSummary{
		OpeningNumber: openingsspec.OpeningNumber(number), Title: "Opening",
		FirstPublishedAt: at,
	}
	return r
}

func name(r openingsspec.OpeningSearchResult) string {
	return fmt.Sprintf("%s#%d", r.Org.Domain, r.Opening.OpeningNumber)
}

// fakeTenant answers a search over its own results as a tenant does: ordered,
// after the asked position, and through JSON, as between tenants.
type fakeTenant struct {
	results []result
	orgs    []openingsspec.TenantSuggestedOrg
	// fail decides whether a call fails; slow calls wait for their context.
	fail  func() bool
	slow  bool
	mu    sync.Mutex
	calls int
}

func (f *fakeTenant) begin(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.slow {
		f.mu.Unlock()
		<-ctx.Done()
		f.mu.Lock()
		return ctx.Err()
	}
	if f.fail != nil && f.fail() {
		return errors.New("tenant is down")
	}
	return nil
}

func (f *fakeTenant) page(
	ctx context.Context, query openingsspec.OpeningSearchQuery,
) (openingsspec.TenantSearchOpeningsResponse, error) {
	var response openingsspec.TenantSearchOpeningsResponse
	if err := f.begin(ctx); err != nil {
		return response, err
	}
	sorted := slices.Clone(f.results)
	slices.SortFunc(sorted, func(a, b result) int {
		return a.Position().Compare(b.Position())
	})
	for _, r := range sorted {
		if query.After != nil && query.After.Compare(r.Position()) >= 0 {
			continue
		}
		if len(response.Results) == int(query.EffectiveLimit()) {
			response.HasMore = true
			break
		}
		response.Results = append(response.Results, r)
	}
	data, err := json.Marshal(response)
	if err != nil {
		return response, err
	}
	var decoded openingsspec.TenantSearchOpeningsResponse
	return decoded, json.Unmarshal(data, &decoded)
}

type fakeMesh map[directory.TenantID]*fakeTenant

func (m fakeMesh) Page(
	ctx context.Context, tenant directory.TenantID,
	query openingsspec.OpeningSearchQuery,
) (openingsspec.TenantSearchOpeningsResponse, error) {
	return m[tenant].page(ctx, query)
}

func (m fakeMesh) Suggestions(
	ctx context.Context, tenant directory.TenantID,
	_ openingsspec.SuggestOpeningOrgsQuery,
) (openingsspec.TenantSuggestOpeningOrgsResponse, error) {
	if err := m[tenant].begin(ctx); err != nil {
		return openingsspec.TenantSuggestOpeningOrgsResponse{}, err
	}
	return openingsspec.TenantSuggestOpeningOrgsResponse{Orgs: m[tenant].orgs}, nil
}

type fakeHome struct{ tenant *fakeTenant }

func (f fakeHome) Page(
	ctx context.Context, query openingsspec.OpeningSearchQuery,
) (openingsspec.TenantSearchOpeningsResponse, error) {
	return f.tenant.page(ctx, query)
}

func (f fakeHome) Suggestions(
	ctx context.Context, _ openingsspec.SuggestOpeningOrgsQuery,
) (openingsspec.TenantSuggestOpeningOrgsResponse, error) {
	if err := f.tenant.begin(ctx); err != nil {
		return openingsspec.TenantSuggestOpeningOrgsResponse{}, err
	}
	return openingsspec.TenantSuggestOpeningOrgsResponse{Orgs: f.tenant.orgs}, nil
}

var tenantNames = []directory.TenantID{"sgp", "usa1", "deu", "ind1", "jpn", "bra", "fra", "zaf", "aus", "can"}

func searcher(tenants []*fakeTenant) Searcher {
	mesh := fakeMesh{}
	for i, tenant := range tenants {
		mesh[tenantNames[i]] = tenant
	}
	return Searcher{
		Local: fakeHome{tenants[0]}, Remote: mesh, Home: tenantNames[0],
		Tenants: tenantNames[:len(tenants)],
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func pageQuery(size int) openingsspec.OpeningSearchQuery {
	limit := openingsspec.OpeningSearchPageSize(size)
	return openingsspec.OpeningSearchQuery{
		OpeningSearchFilters: openingsspec.OpeningSearchFilters{Limit: &limit},
	}
}

// randomTenants spreads Openings with many equal sort values over tenants.
// With copies, an Opening can be in two tenants. want is the order of one
// database that holds each Opening once.
func randomTenants(random *rand.Rand, copies bool) ([]*fakeTenant, []string) {
	count := 1 + random.IntN(5)
	tenants := make([]*fakeTenant, count)
	for i := range tenants {
		tenants[i] = &fakeTenant{}
	}
	at := time.Date(2026, 10, 1, 1, 0, 0, 0, time.UTC)
	ranks := []float32{0, 0.25, 0.5, math.Nextafter32(0.5, 1)}
	domains := []string{"a.example.com", "a-b.example.com", "ab.example.com", "b.example.com"}
	all := map[string]result{}
	for range random.IntN(40) {
		r := item(ranks[random.IntN(len(ranks))], random.Int32N(2),
			at.Add(time.Duration(random.IntN(3))*time.Microsecond),
			domains[random.IntN(len(domains))], 1+random.Int32N(12))
		id := name(r.OpeningSearchResult)
		if _, ok := all[id]; ok {
			continue
		}
		all[id] = r
		first := random.IntN(count)
		tenants[first].results = append(tenants[first].results, r)
		if copies && count > 1 && random.IntN(3) == 0 {
			second := (first + 1 + random.IntN(count-1)) % count
			tenants[second].results = append(tenants[second].results, r)
		}
	}
	sorted := make([]result, 0, len(all))
	for _, r := range all {
		sorted = append(sorted, r)
	}
	slices.SortFunc(sorted, func(a, b result) int {
		return a.Position().Compare(b.Position())
	})
	want := []string{}
	for _, r := range sorted {
		want = append(want, name(r.OpeningSearchResult))
	}
	return tenants, want
}

func TestMergedPagesEqualOneSortedList(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 11))
	for trial := range 300 {
		tenants, want := randomTenants(random, trial%2 == 0)
		s := searcher(tenants)
		for size := 1; size <= min(len(want)+1, openingsspec.MaxOpeningSearchLimit); size++ {
			got := []string{}
			var key *common.PaginationKey
			for pages := 0; ; pages++ {
				page, err := s.Search(context.Background(), SearchRequest{
					Query: pageQuery(size), PaginationKey: key,
				})
				if err != nil {
					t.Fatalf("trial %d size %d: %v", trial, size, err)
				}
				if len(page.Openings) > size || len(page.Unavailable) != 0 ||
					pages > 2*len(want)+len(tenants) {
					t.Fatalf("trial %d size %d: page %d = %+v", trial, size, pages, page)
				}
				for _, r := range page.Openings {
					got = append(got, name(r))
				}
				if page.NextPaginationKey == nil {
					break
				}
				key = page.NextPaginationKey
			}
			if !slices.Equal(got, want) {
				t.Fatalf("trial %d size %d:\ngot  %v\nwant %v", trial, size, got, want)
			}
		}
	}
}

// A tenant that fails on one page and returns later loses nothing. As the page
// does, the walk asks the same page again only when the list would end there.
func TestPagingKeepsEveryOpeningWhenTenantsFailAndReturn(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 5))
	for trial := range 300 {
		tenants, want := randomTenants(random, false)
		for _, tenant := range tenants[1:] {
			tenant.fail = func() bool { return random.IntN(3) == 0 }
		}
		// One goroutine at a time may use the generator.
		var mu sync.Mutex
		for _, tenant := range tenants[1:] {
			fail := tenant.fail
			tenant.fail = func() bool { mu.Lock(); defer mu.Unlock(); return fail() }
		}
		s := searcher(tenants)
		size := 1 + random.IntN(5)
		got := []string{}
		var key *common.PaginationKey
		for calls := 0; ; calls++ {
			page, err := s.Search(context.Background(), SearchRequest{
				Query: pageQuery(size), PaginationKey: key,
			})
			if err != nil || calls > 1000 {
				t.Fatalf("trial %d: %v after %d calls", trial, err, calls)
			}
			if page.NextPaginationKey == nil && len(page.Unavailable) > 0 {
				continue
			}
			for _, r := range page.Openings {
				got = append(got, name(r))
			}
			if page.NextPaginationKey == nil {
				break
			}
			key = page.NextPaginationKey
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("trial %d size %d:\ngot  %v\nwant %v", trial, size, got, want)
		}
	}
}

func opening(domain string, number int32) result {
	return item(0, 0, time.Date(2026, 10, 1, 1, 0, int(number), 0, time.UTC), domain, number)
}

func names(results []openingsspec.OpeningSearchResult) []string {
	got := []string{}
	for _, r := range results {
		got = append(got, name(r))
	}
	return got
}

func TestSecondCopyOfAnOpeningMovesBothTenantsPastIt(t *testing.T) {
	shared := opening("a.example.com", 5)
	home := &fakeTenant{results: []result{shared, opening("a.example.com", 1)}}
	other := &fakeTenant{results: []result{shared, opening("b.example.com", 2)}}
	s := searcher([]*fakeTenant{home, other})
	first, err := s.Search(context.Background(), SearchRequest{Query: pageQuery(1)})
	if err != nil || !slices.Equal(names(first.Openings), []string{"a.example.com#5"}) ||
		first.NextPaginationKey == nil {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := s.Search(context.Background(), SearchRequest{
		Query: pageQuery(5), PaginationKey: first.NextPaginationKey,
	})
	if err != nil || !slices.Equal(names(second.Openings),
		[]string{"b.example.com#2", "a.example.com#1"}) || second.NextPaginationKey != nil {
		t.Fatalf("second page = %+v, %v", second, err)
	}
}

func TestEndedTenantsAreNotAskedAgain(t *testing.T) {
	home := &fakeTenant{results: []result{opening("a.example.com", 9)}}
	other := &fakeTenant{results: []result{
		opening("b.example.com", 3), opening("b.example.com", 2), opening("b.example.com", 1),
	}}
	s := searcher([]*fakeTenant{home, other})
	var key *common.PaginationKey
	for {
		page, err := s.Search(context.Background(), SearchRequest{
			Query: pageQuery(2), PaginationKey: key,
		})
		if err != nil {
			t.Fatal(err)
		}
		if page.NextPaginationKey == nil {
			break
		}
		key = page.NextPaginationKey
	}
	if home.calls != 1 || other.calls != 2 {
		t.Fatalf("home asked %d times, other %d times", home.calls, other.calls)
	}
}

func TestSlowAndFailingTenantsAreNamedAndKeepTheirPlace(t *testing.T) {
	home := &fakeTenant{results: []result{opening("a.example.com", 9), opening("a.example.com", 8)}}
	slow := &fakeTenant{slow: true}
	down := &fakeTenant{results: []result{opening("c.example.com", 7)}, fail: func() bool { return true }}
	s := searcher([]*fakeTenant{home, slow, down})
	s.Deadline = 20 * time.Millisecond
	started := time.Now()
	first, err := s.Search(context.Background(), SearchRequest{Query: pageQuery(1)})
	if err != nil || time.Since(started) > time.Second ||
		!slices.Equal(first.Unavailable, []directory.TenantID{"usa1", "deu"}) ||
		!slices.Equal(names(first.Openings), []string{"a.example.com#9"}) {
		t.Fatalf("first page = %+v, %v after %s", first, err, time.Since(started))
	}
	// A call that the deadline left behind can still hold the lock.
	for _, tenant := range []*fakeTenant{down, slow} {
		tenant.mu.Lock()
		tenant.fail, tenant.slow = nil, false
		tenant.mu.Unlock()
	}
	second, err := s.Search(context.Background(), SearchRequest{
		Query: pageQuery(5), PaginationKey: first.NextPaginationKey,
	})
	if err != nil || len(second.Unavailable) != 0 || second.NextPaginationKey != nil ||
		!slices.Equal(names(second.Openings), []string{"a.example.com#8", "c.example.com#7"}) {
		t.Fatalf("second page = %+v, %v", second, err)
	}
}

// The list ends when every tenant that answered has no more; the page then
// offers to try the missing one again.
func TestListEndsWhileATenantIsMissing(t *testing.T) {
	home := &fakeTenant{results: []result{opening("a.example.com", 9)}}
	down := &fakeTenant{fail: func() bool { return true }}
	page, err := searcher([]*fakeTenant{home, down}).Search(
		context.Background(), SearchRequest{Query: pageQuery(5)})
	if err != nil || page.NextPaginationKey != nil || len(page.Unavailable) != 1 {
		t.Fatalf("page = %+v, %v", page, err)
	}
}

func TestHomeScopeAsksNoOtherTenant(t *testing.T) {
	home := &fakeTenant{results: []result{opening("a.example.com", 9)}}
	other := &fakeTenant{results: []result{opening("b.example.com", 1)}}
	s := searcher([]*fakeTenant{home, other})
	page, err := s.Search(context.Background(), SearchRequest{
		Query: pageQuery(5), Scope: openingsspec.ScopeHome,
	})
	if err != nil || other.calls != 0 || len(page.Openings) != 1 {
		t.Fatalf("page = %+v, %v", page, err)
	}
}

func TestFailureOfTheHomeTenantOrTheRequestFailsTheSearch(t *testing.T) {
	home := &fakeTenant{fail: func() bool { return true }}
	if _, err := searcher([]*fakeTenant{home}).Search(
		context.Background(), SearchRequest{Query: pageQuery(5)}); err == nil {
		t.Fatal("a failing home tenant answered")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := searcher([]*fakeTenant{{}, {slow: true}})
	if _, err := s.Search(ctx, SearchRequest{Query: pageQuery(5)}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled search: %v", err)
	}
}

func matchRequest(text string) openingsspec.OpeningSearchQuery {
	query := pageQuery(1)
	ideal := hub.IdealJob(text)
	query.Sort, query.IdealJobText = new(openingsspec.SortIdealJobMatch), &ideal
	return query
}

func TestPaginationKeyBindsTheSearch(t *testing.T) {
	results := []result{opening("a.example.com", 2), opening("a.example.com", 1)}
	tenants := []*fakeTenant{{results: results}, {}}
	s := searcher(tenants)
	const text = "zebrafinch"
	first, err := s.Search(context.Background(), SearchRequest{Query: matchRequest(text)})
	if err != nil || first.NextPaginationKey == nil {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	data, err := base64.RawURLEncoding.DecodeString(string(*first.NextPaginationKey))
	if err != nil || strings.Contains(string(data), text) {
		t.Fatalf("key %s holds the ideal-job text (%v)", data, err)
	}
	keyword := openingsspec.OpeningSearchKeyword("designer")
	filtered := matchRequest(text)
	filtered.Keyword = &keyword
	for label, request := range map[string]SearchRequest{
		"other text":   {Query: matchRequest("other")},
		"other sort":   {Query: pageQuery(1)},
		"other filter": {Query: filtered},
		"other scope":  {Query: matchRequest(text), Scope: openingsspec.ScopeHome},
	} {
		calls := tenants[0].calls
		request.PaginationKey = first.NextPaginationKey
		if _, err := s.Search(context.Background(), request); !errors.Is(err, ErrInvalidPaginationKey) ||
			tenants[0].calls != calls {
			t.Errorf("%s: %v", label, err)
		}
	}
	// A page size is not part of the search.
	other := matchRequest(text)
	other.Limit = new(openingsspec.OpeningSearchPageSize(5))
	if _, err := s.Search(context.Background(), SearchRequest{
		Query: other, PaginationKey: first.NextPaginationKey,
	}); err != nil {
		t.Fatalf("other limit: %v", err)
	}
}

// The browser can send any key: each tenant, position, and end mark in it is
// checked before a tenant is asked.
func TestForgedPaginationKeysAreRefused(t *testing.T) {
	tenants := []*fakeTenant{{}, {}}
	s := searcher(tenants)
	binding, err := bindingOf(pageQuery(1), "")
	if err != nil {
		t.Fatal(err)
	}
	position := `{"rank":0,"matched_tags":0,"first_published_at":"2026-10-01T01:00:00Z",` +
		`"domain":"a.example.com","opening_number":1}`
	forge := func(body string) common.PaginationKey {
		return common.PaginationKey(base64.RawURLEncoding.EncodeToString([]byte(body)))
	}
	places := func(tenants string) common.PaginationKey {
		return forge(`{"binding":"` + binding + `","tenants":` + tenants + `}`)
	}
	good := places(`{"usa1":{"after":` + position + `},"sgp":{"end":true}}`)
	if _, err := s.Search(context.Background(), SearchRequest{
		Query: pageQuery(1), PaginationKey: &good,
	}); err != nil {
		t.Fatalf("well-formed key: %v", err)
	}
	tenants[1].calls = 0
	for label, key := range map[string]common.PaginationKey{
		"not base64":       "!!",
		"not JSON":         forge("nothing"),
		"trailing data":    forge(`{"binding":"` + binding + `","tenants":{}}{}`),
		"unknown member":   forge(`{"binding":"` + binding + `","tenants":{},"url":"x"}`),
		"no tenants":       forge(`{"binding":"` + binding + `"}`),
		"other binding":    forge(`{"binding":"0","tenants":{}}`),
		"unknown tenant":   places(`{"evil.example.com":{"end":true}}`),
		"tenant not asked": places(`{"deu":{"end":true}}`),
		"empty place":      places(`{"usa1":{}}`),
		"both marks":       places(`{"usa1":{"end":true,"after":` + position + `}}`),
		"negative rank":    places(`{"usa1":{"after":` + strings.Replace(position, `"rank":0`, `"rank":-1`, 1) + `}}`),
		"huge rank":        places(`{"usa1":{"after":` + strings.Replace(position, `"rank":0`, `"rank":1e99`, 1) + `}}`),
		"many tags":        places(`{"usa1":{"after":` + strings.Replace(position, `"matched_tags":0`, `"matched_tags":6`, 1) + `}}`),
		"ancient time":     places(`{"usa1":{"after":` + strings.Replace(position, "2026", "0001", 1) + `}}`),
		"bad domain":       places(`{"usa1":{"after":` + strings.Replace(position, "a.example.com", "x", 1) + `}}`),
		"number zero":      places(`{"usa1":{"after":` + strings.Replace(position, `"opening_number":1`, `"opening_number":0`, 1) + `}}`),
		"too long":         common.PaginationKey(strings.Repeat("a", openingsspec.MaxOpeningSearchPaginationKey+1)),
	} {
		if _, err := s.Search(context.Background(), SearchRequest{
			Query: pageQuery(1), PaginationKey: &key,
		}); !errors.Is(err, ErrInvalidPaginationKey) {
			t.Errorf("%s: %v", label, err)
		}
	}
	if tenants[1].calls != 0 {
		t.Fatalf("a refused key asked a tenant %d times", tenants[1].calls)
	}
}

func TestPaginationKeyFitsTenTenantsWithTheLongestDomains(t *testing.T) {
	label := strings.Repeat("a", 61)
	places := map[directory.TenantID]place{}
	for _, tenant := range tenantNames {
		domain := strings.Join([]string{label, label, label, label}, ".") + ".com"
		at := position(math.SmallestNonzeroFloat32, 5,
			time.Date(2026, 12, 31, 23, 59, 59, 999999000, time.UTC), domain, math.MaxInt32)
		places[tenant] = place{After: &at}
	}
	key, err := encodePlaces(strings.Repeat("f", 64), places)
	if err != nil || len(key) > openingsspec.MaxOpeningSearchPaginationKey {
		t.Fatalf("key of %d bytes, %v", len(key), err)
	}
}

func suggestion(sortName, domain string) openingsspec.TenantSuggestedOrg {
	suggested := openingsspec.TenantSuggestedOrg{SortName: sortName}
	suggested.Org.Domain = position(0, 0, time.Time{}, domain, 1).Domain
	return suggested
}

func TestSuggestMergesEveryTenantAndCapsAtTen(t *testing.T) {
	home := &fakeTenant{orgs: []openingsspec.TenantSuggestedOrg{
		suggestion("a-c", "h1.example.com"), suggestion("z", "h2.example.com"),
		suggestion("éa", "h3.example.com"),
	}}
	other := &fakeTenant{orgs: []openingsspec.TenantSuggestedOrg{
		suggestion("ab", "o1.example.com"), suggestion("z", "h2.example.com"),
	}}
	for i := range 8 {
		other.orgs = append(other.orgs, suggestion("zz", fmt.Sprintf("p%d.example.com", i)))
	}
	down := &fakeTenant{fail: func() bool { return true }}
	got, err := searcher([]*fakeTenant{home, other, down}).Suggest(
		context.Background(), SuggestRequest{Query: openingsspec.SuggestOpeningOrgsQuery{Query: "ab"}})
	if err != nil || !slices.Equal(got.Unavailable, []directory.TenantID{"deu"}) {
		t.Fatalf("suggestions = %+v, %v", got, err)
	}
	domains := []string{}
	for _, org := range got.Orgs {
		domains = append(domains, string(org.Domain))
	}
	want := []string{"h1.example.com", "o1.example.com", "h2.example.com", "p0.example.com",
		"p1.example.com", "p2.example.com", "p3.example.com", "p4.example.com",
		"p5.example.com", "p6.example.com"}
	if !slices.Equal(domains, want) {
		t.Fatalf("domains = %v", domains)
	}
}
