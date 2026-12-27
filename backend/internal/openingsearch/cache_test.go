package openingsearch

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/directory"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/answercache"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func keptSearcher(tenants []*fakeTenant) (Searcher, *clock) {
	clock := &clock{now: time.Unix(1_000_000, 0)}
	s := searcher(tenants)
	s.Cache = answercache.New(5*time.Minute, 1<<20, clock.Now)
	s.Pauses = NewPauses(clock.Now)
	return s, clock
}

func (f *fakeTenant) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeTenant) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = nil
	if down {
		f.fail = func() bool { return true }
	}
}

func search(t *testing.T, s Searcher, request SearchRequest) SearchResult {
	t.Helper()
	result, err := s.Search(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

var missing = []directory.TenantID{"usa1"}

func TestAPausedTenantIsNotAskedUntilThePauseEndsOrTheUserRetries(t *testing.T) {
	home := &fakeTenant{}
	other := &fakeTenant{results: []result{opening("b.example.com", 1)}}
	s, clock := keptSearcher([]*fakeTenant{home, other})
	// A keyword search, which is never kept.
	keyword := openingsspec.OpeningSearchKeyword("engineer")
	query := pageQuery(5)
	query.Keyword = &keyword
	request := SearchRequest{Query: query}

	other.setDown(true)
	if got := search(t, s, request); !slices.Equal(got.Unavailable, missing) {
		t.Fatalf("failing tenant = %+v", got)
	}
	other.setDown(false)
	clock.pass(PauseTime - time.Nanosecond)
	// The pause is of the process: it holds for every search.
	for _, other := range []SearchRequest{request, {Query: pageQuery(2)}} {
		if got := search(t, s, other); !slices.Equal(got.Unavailable, missing) {
			t.Fatalf("during the pause = %+v", got)
		}
	}
	suggested, err := s.Suggest(context.Background(), SuggestRequest{
		Query: openingsspec.SuggestOpeningOrgsQuery{Query: "ab"},
	})
	if err != nil || !slices.Equal(suggested.Unavailable, missing) || other.asked() != 1 {
		t.Fatalf("paused tenant asked %d times: %+v, %v", other.asked(), suggested, err)
	}
	// A retry asks at once, and an answer ends the pause.
	retry := request
	retry.RetryUnavailable = true
	if got := search(t, s, retry); len(got.Unavailable) != 0 || len(got.Openings) != 1 {
		t.Fatalf("retry = %+v", got)
	}
	if got := search(t, s, request); len(got.Unavailable) != 0 || other.asked() != 3 {
		t.Fatalf("after the retry = %+v", got)
	}

	other.setDown(true)
	search(t, s, request)
	other.setDown(false)
	clock.pass(PauseTime)
	if got := search(t, s, request); len(got.Unavailable) != 0 || other.asked() != 5 {
		t.Fatalf("after the pause = %+v", got)
	}
}

func TestARefusalOrACancelledRequestPausesNoTenant(t *testing.T) {
	other := &fakeTenant{slow: true}
	s, _ := keptSearcher([]*fakeTenant{{}, other})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := s.Search(ctx, SearchRequest{Query: pageQuery(5)}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled search: %v", err)
	}
	if s.Pauses.paused("usa1") {
		t.Fatal("a cancelled request paused a tenant")
	}
	for name, tc := range map[string]struct {
		err    error
		pauses bool
	}{
		"refused query": {ProblemError{Problem: problem.ValidationFailedError}, false},
		"no region":     {ProblemError{Problem: hubproblem.RegionUnavailableError}, true},
		"transport":     {errors.New("connection refused"), true},
		"deadline":      {context.DeadlineExceeded, true},
	} {
		if isNoAnswer(tc.err) != tc.pauses {
			t.Errorf("%s: pauses = %t", name, !tc.pauses)
		}
	}
}

func TestAnAnswerByFixedFiltersIsKeptForEveryUser(t *testing.T) {
	home := &fakeTenant{results: []result{opening("a.example.com", 9)}}
	other := &fakeTenant{results: []result{opening("b.example.com", 2), opening("b.example.com", 1)}}
	s, clock := keptSearcher([]*fakeTenant{home, other})
	request := SearchRequest{Query: pageQuery(2)}
	first := search(t, s, request)
	// Another user's same search: the home tenant is read again, the other
	// tenant is not asked, and the result is the same.
	second := search(t, s, request)
	if home.asked() != 2 || other.asked() != 1 ||
		!slices.Equal(names(first.Openings), names(second.Openings)) {
		t.Fatalf("home asked %d, other %d times", home.asked(), other.asked())
	}
	// The next page is another answer, kept on its own.
	next := SearchRequest{Query: pageQuery(2), PaginationKey: first.NextPaginationKey}
	page := search(t, s, next)
	search(t, s, next)
	if other.asked() != 2 || !slices.Equal(names(page.Openings), []string{"b.example.com#1"}) {
		t.Fatalf("other asked %d times: %+v", other.asked(), page)
	}
	// A paused tenant with a kept answer is not missing.
	s.Pauses.failed("usa1")
	if got := search(t, s, request); len(got.Unavailable) != 0 || len(got.Openings) != 2 {
		t.Fatalf("paused tenant with a kept answer = %+v", got)
	}
	clock.pass(5 * time.Minute)
	other.setDown(true)
	if got := search(t, s, request); !slices.Equal(got.Unavailable, missing) || other.asked() != 3 {
		t.Fatalf("after expiry = %+v, asked %d times", got, other.asked())
	}
}

func TestWhatIsNeverKept(t *testing.T) {
	keyword := openingsspec.OpeningSearchKeyword("engineer")
	keyed := pageQuery(2)
	keyed.Keyword = &keyword
	for name, query := range map[string]openingsspec.OpeningSearchQuery{
		"keyword":   keyed,
		"ideal job": matchRequest("zebrafinch"),
	} {
		other := &fakeTenant{}
		s, _ := keptSearcher([]*fakeTenant{{}, other})
		for range 2 {
			search(t, s, SearchRequest{Query: query})
		}
		if other.asked() != 2 {
			t.Errorf("%s: asked %d times", name, other.asked())
		}
	}

	other := &fakeTenant{}
	s, _ := keptSearcher([]*fakeTenant{{}, other})
	for range 2 {
		if _, err := s.Suggest(context.Background(), SuggestRequest{
			Query: openingsspec.SuggestOpeningOrgsQuery{Query: "ab"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if other.asked() != 2 {
		t.Errorf("suggestions: asked %d times", other.asked())
	}

	// A failure is not an answer.
	other.setDown(true)
	retried := SearchRequest{Query: pageQuery(2), RetryUnavailable: true}
	search(t, s, retried)
	other.setDown(false)
	if got := search(t, s, retried); len(got.Unavailable) != 0 || other.asked() != 4 {
		t.Errorf("after a failure: %+v, asked %d times", got, other.asked())
	}
	if _, ok := s.cacheKey(s.Home, pageQuery(2)); ok {
		t.Error("the home tenant's answer has a cache key")
	}
}

func TestEveryPartOfASearchIsInItsCacheKey(t *testing.T) {
	s, _ := keptSearcher([]*fakeTenant{{}, {}})
	domain := opening("a.example.com", 1).Org.Domain
	after := opening("a.example.com", 1).Position()
	seen := map[string]string{}
	add := func(name string, tenant directory.TenantID, change func(*openingsspec.OpeningSearchQuery)) {
		query := pageQuery(2)
		change(&query)
		key, ok := s.cacheKey(tenant, query)
		if !ok || seen[key] != "" {
			t.Errorf("%s: key %q, %t, as %s", name, key, ok, seen[key])
		}
		seen[key] = name
	}
	nothing := func(*openingsspec.OpeningSearchQuery) {}
	add("plain", "usa1", nothing)
	add("tenant", "deu", nothing)
	add("size", "usa1", func(q *openingsspec.OpeningSearchQuery) {
		q.Limit = new(openingsspec.OpeningSearchPageSize(3))
	})
	add("position", "usa1", func(q *openingsspec.OpeningSearchQuery) { q.After = &after })
	add("org", "usa1", func(q *openingsspec.OpeningSearchQuery) { q.OrgDomain = &domain })
	add("country", "usa1", func(q *openingsspec.OpeningSearchQuery) {
		q.WorkCountries = []common.CountryCode{"SG"}
	})
	add("tag", "usa1", func(q *openingsspec.OpeningSearchQuery) {
		q.TagOIDs = []common.OpeningTagOID{"golang"}
	})
	add("salary", "usa1", func(q *openingsspec.OpeningSearchQuery) {
		q.SalaryDisclosed = new(true)
	})
}
