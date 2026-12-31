package openingsearch

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/directory"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/orgs"

	"backend/internal/answercache"
	"backend/internal/fanout"
)

// Local answers from the tenant's own database. Reader is one.
type Local interface {
	Page(context.Context, openingsspec.OpeningSearchQuery) (
		openingsspec.TenantSearchOpeningsResponse, error)
	Suggestions(context.Context, openingsspec.SuggestOpeningOrgsQuery) (
		openingsspec.TenantSuggestOpeningOrgsResponse, error)
}

// Remote asks another tenant. A request names no viewer (OPN-SRCH-002), and a
// call must end when its context does.
type Remote interface {
	Page(context.Context, directory.TenantID, openingsspec.OpeningSearchQuery) (
		openingsspec.TenantSearchOpeningsResponse, error)
	Suggestions(context.Context, directory.TenantID, openingsspec.SuggestOpeningOrgsQuery) (
		openingsspec.TenantSuggestOpeningOrgsResponse, error)
}

// Searcher asks every tenant and merges the answers. It needs no directory:
// the tenants come from the country table.
type Searcher struct {
	Local  Local
	Remote Remote
	Home   directory.TenantID
	// Tenants lists every tenant, Home included, in country table order.
	Tenants []directory.TenantID
	// Deadline bounds each remote call; zero means fanout.DefaultDeadline.
	Deadline time.Duration
	// Cache keeps the answers of other tenants to searches by fixed filters,
	// and Pauses the tenants that did not answer. Both are shared by every
	// request of the process; nil turns one off.
	Cache  *answercache.Cache
	Pauses *Pauses
	Log    *slog.Logger
}

// SearchRequest is one page of a Hub user's search. Query has no position:
// PaginationKey holds one for each tenant.
type SearchRequest struct {
	Query         openingsspec.OpeningSearchQuery
	Scope         openingsspec.OpeningSearchScope
	PaginationKey *common.PaginationKey
	// RetryUnavailable asks paused tenants too.
	RetryUnavailable bool
}

type SearchResult struct {
	Openings          []openingsspec.OpeningSearchResult
	NextPaginationKey *common.PaginationKey
	// Unavailable lists the tenants that did not answer, in table order.
	Unavailable []directory.TenantID
}

func (s Searcher) scope(scope openingsspec.OpeningSearchScope) []directory.TenantID {
	if scope == openingsspec.ScopeHome {
		return []directory.TenantID{s.Home}
	}
	return s.Tenants
}

// gather asks every tenant of asked together. The home tenant answers from its
// database without a deadline of its own, and its failure fails the request.
// Another tenant that fails or is late is unavailable, and so is a paused one,
// which is not asked unless retry is set. A request that its caller cancelled
// says nothing about any tenant.
func gather[R any](
	ctx context.Context, s Searcher, asked []directory.TenantID, retry bool,
	local func(context.Context) (R, error),
	remote func(context.Context, directory.TenantID) (R, error),
) (map[directory.TenantID]R, []directory.TenantID, error) {
	remotes := map[directory.TenantID]struct{}{}
	for _, tenant := range asked {
		if tenant != s.Home && (retry || !s.Pauses.paused(tenant)) {
			remotes[tenant] = struct{}{}
		}
	}
	others := make(chan map[directory.TenantID]fanout.Result[R], 1)
	go func() {
		others <- fanout.Do(ctx, remotes, func(
			ctx context.Context, tenant directory.TenantID, _ struct{},
		) (R, error) {
			return remote(ctx, tenant)
		}, s.Deadline)
	}()
	answers := map[directory.TenantID]R{}
	var homeErr error
	if slices.Contains(asked, s.Home) {
		answers[s.Home], homeErr = local(ctx)
	}
	results := <-others
	if homeErr != nil {
		return nil, nil, homeErr
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	var unavailable []directory.TenantID
	for _, tenant := range asked {
		result, ok := results[tenant]
		switch {
		case tenant == s.Home:
		case !ok:
			unavailable = append(unavailable, tenant)
		case result.Err != nil:
			// The error names the relay or a problem type, never the query.
			s.Log.WarnContext(ctx, "Opening search tenant did not answer",
				"tenant", string(tenant), "error", result.Err)
			if isNoAnswer(result.Err) {
				s.Pauses.failed(tenant)
			}
			unavailable = append(unavailable, tenant)
		default:
			s.Pauses.answered(tenant)
			answers[tenant] = result.Value
		}
	}
	return answers, unavailable, nil
}

// stream is one tenant's page while it is merged.
type stream struct {
	tenant  directory.TenantID
	results []openingsspec.TenantOpeningSearchResult
	next    int
	more    bool
}

func (s *stream) exhaustedEarly() bool { return s.more && s.next == len(s.results) }

type openingID struct {
	domain orgs.OrgDomain
	number openingsspec.OpeningNumber
}

// merge takes at most limit results from the streams in the order of
// OPN-SRCH-005. A second copy of an Opening, which two tenants can hold for a
// short time after a migration, is passed over, also after the last result of
// the page. The page is short when one tenant's part ends while that tenant has
// more, since its next result can precede the others'.
func merge(streams []*stream, limit int) []openingsspec.OpeningSearchResult {
	page := []openingsspec.OpeningSearchResult{}
	seen := map[openingID]bool{}
	for {
		var best *stream
		var head openingsspec.OpeningSearchPosition
		for _, s := range streams {
			if s.next == len(s.results) {
				continue
			}
			position := s.results[s.next].Position()
			if best == nil || position.Compare(head) < 0 {
				best, head = s, position
			}
		}
		if best == nil {
			return page
		}
		id := openingID{head.Domain, head.OpeningNumber}
		if !seen[id] {
			if len(page) == limit ||
				slices.ContainsFunc(streams, (*stream).exhaustedEarly) {
				return page
			}
			seen[id] = true
			page = append(page, best.results[best.next].OpeningSearchResult)
		}
		best.next++
	}
}

// cacheKey names another tenant's answer to query, for the searches whose
// answer may be kept: by fixed filters only. A keyword or an ideal-job text is
// one user's own, and the home tenant's Openings are read from its database.
func (s Searcher) cacheKey(
	tenant directory.TenantID, query openingsspec.OpeningSearchQuery,
) (string, bool) {
	if s.Cache == nil || tenant == s.Home || query.Keyword != nil ||
		query.IdealJobText != nil ||
		query.EffectiveSort() == openingsspec.SortIdealJobMatch {
		return "", false
	}
	data, err := json.Marshal(struct {
		Tenant  directory.TenantID
		Filters filters
		Sort    openingsspec.OpeningSearchSort
		After   *openingsspec.OpeningSearchPosition
		Limit   int32
	}{tenant, filtersFor(query), query.EffectiveSort(), query.After, query.EffectiveLimit()})
	return string(data), err == nil
}

func (s Searcher) cached(key string) (openingsspec.TenantSearchOpeningsResponse, bool) {
	var answer openingsspec.TenantSearchOpeningsResponse
	data, ok := s.Cache.Get(key)
	if !ok || json.Unmarshal(data, &answer) != nil {
		return openingsspec.TenantSearchOpeningsResponse{}, false
	}
	return answer, true
}

// Search answers one page. It never logs the query or the ideal-job text
// (OPN-SRCH-008).
func (s Searcher) Search(ctx context.Context, request SearchRequest) (SearchResult, error) {
	scope := s.scope(request.Scope)
	binding, err := bindingOf(request.Query, request.Scope)
	if err != nil {
		return SearchResult{}, err
	}
	places, err := decodePlaces(request.PaginationKey, binding, scope)
	if err != nil {
		return SearchResult{}, err
	}
	asked := []directory.TenantID{}
	// Built before any call: a call that the deadline left behind can still
	// read its query while the places change below.
	queries := map[directory.TenantID]openingsspec.OpeningSearchQuery{}
	cached := map[directory.TenantID]openingsspec.TenantSearchOpeningsResponse{}
	keys := map[directory.TenantID]string{}
	uncached := []directory.TenantID{}
	for _, tenant := range scope {
		if places[tenant].End {
			continue
		}
		asked = append(asked, tenant)
		query := request.Query
		query.After = places[tenant].After
		queries[tenant] = query
		// A tenant with a kept answer is not asked, and not missing while
		// paused.
		if key, ok := s.cacheKey(tenant, query); ok {
			if answer, hit := s.cached(key); hit {
				cached[tenant] = answer
				continue
			}
			keys[tenant] = key
		}
		uncached = append(uncached, tenant)
	}
	answers, unavailable, err := gather(ctx, s, uncached, request.RetryUnavailable,
		func(ctx context.Context) (openingsspec.TenantSearchOpeningsResponse, error) {
			return s.Local.Page(ctx, queries[s.Home])
		},
		func(ctx context.Context, tenant directory.TenantID) (
			openingsspec.TenantSearchOpeningsResponse, error,
		) {
			return s.Remote.Page(ctx, tenant, queries[tenant])
		})
	if err != nil {
		return SearchResult{}, err
	}
	for tenant, key := range keys {
		if answer, ok := answers[tenant]; ok {
			data, err := json.Marshal(answer)
			if err != nil {
				return SearchResult{}, err
			}
			s.Cache.Put(key, data)
		}
	}
	maps.Copy(answers, cached)
	streams := []*stream{}
	for _, tenant := range asked {
		if answer, ok := answers[tenant]; ok {
			streams = append(streams, &stream{
				tenant: tenant, results: answer.Results, more: answer.HasMore,
			})
		}
	}
	result := SearchResult{
		Openings:    merge(streams, int(request.Query.EffectiveLimit())),
		Unavailable: unavailable,
	}
	// A tenant that did not answer keeps its place. The list ends when no
	// tenant that answered has more.
	more := false
	for _, st := range streams {
		switch {
		case st.next == len(st.results) && !st.more:
			places[st.tenant] = place{End: true}
			continue
		case st.next > 0:
			position := st.results[st.next-1].Position()
			places[st.tenant] = place{After: &position}
		}
		more = true
	}
	if more {
		key, err := encodePlaces(binding, places)
		if err != nil {
			return SearchResult{}, err
		}
		result.NextPaginationKey = &key
	}
	return result, nil
}

type SuggestRequest struct {
	Query openingsspec.SuggestOpeningOrgsQuery
	Scope openingsspec.OpeningSearchScope
	// RetryUnavailable asks paused tenants too.
	RetryUnavailable bool
}

type SuggestResult struct {
	Orgs        []openingsspec.PublicOrg
	Unavailable []directory.TenantID
}

// Suggest merges the Org suggestions of every tenant (OPN-SRCH-007). It never
// logs the query.
func (s Searcher) Suggest(ctx context.Context, request SuggestRequest) (SuggestResult, error) {
	asked := s.scope(request.Scope)
	answers, unavailable, err := gather(ctx, s, asked, request.RetryUnavailable,
		func(ctx context.Context) (openingsspec.TenantSuggestOpeningOrgsResponse, error) {
			return s.Local.Suggestions(ctx, request.Query)
		},
		func(ctx context.Context, tenant directory.TenantID) (
			openingsspec.TenantSuggestOpeningOrgsResponse, error,
		) {
			return s.Remote.Suggestions(ctx, tenant, request.Query)
		})
	if err != nil {
		return SuggestResult{}, err
	}
	suggestions := []openingsspec.TenantSuggestedOrg{}
	for _, tenant := range asked {
		suggestions = append(suggestions, answers[tenant].Orgs...)
	}
	slices.SortStableFunc(suggestions, func(a, b openingsspec.TenantSuggestedOrg) int {
		return cmp.Or(cmp.Compare(a.SortName, b.SortName),
			cmp.Compare(a.Org.Domain, b.Org.Domain))
	})
	result := SuggestResult{Orgs: []openingsspec.PublicOrg{}, Unavailable: unavailable}
	seen := map[orgs.OrgDomain]bool{}
	for _, suggestion := range suggestions {
		if len(result.Orgs) == openingsspec.MaxOpeningOrgSuggestions {
			break
		}
		if !seen[suggestion.Org.Domain] {
			seen[suggestion.Org.Domain] = true
			result.Orgs = append(result.Orgs, suggestion.Org)
		}
	}
	return result, nil
}
