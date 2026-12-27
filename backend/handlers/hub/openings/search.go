package openings

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/middleware"
	"backend/internal/openingsearch"
)

// Search asks every tenant, or only the home tenant (OPN-SRCH-001, 002). The
// match sort reads the caller's own ideal job, the only viewer data that
// another tenant may receive (OPN-SRCH-014). It never logs the query or the
// text (OPN-SRCH-008).
func Search(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request openingsspec.SearchOpeningsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		query := openingsspec.OpeningSearchQuery{
			OpeningSearchFilters: request.OpeningSearchFilters, Sort: request.Sort,
		}
		if request.EffectiveSort() == openingsspec.SortIdealJobMatch {
			identity, _ := middleware.HubIdentityFromContext(r.Context())
			idealJob, err := s.Queries.GetHubIdealJob(r.Context(), identity.UserDID)
			if errors.Is(err, pgx.ErrNoRows) {
				s.AuthenticationProblem(
					r.Context(), w, hubproblem.AuthenticationRequiredError,
					hubauthn.BearerChallenge,
				)
				return
			}
			if err != nil {
				s.InternalError(r.Context(), w, "read Hub ideal job", err)
				return
			}
			// Checked before any tenant is asked (OPN-SRCH-013).
			if !idealJob.Valid {
				s.Problem(r.Context(), w, hubproblem.IdealJobMissingError)
				return
			}
			text := hubspec.IdealJob(idealJob.String)
			query.IdealJobText = &text
		}
		result, err := s.OpeningSearch.Search(r.Context(), openingsearch.SearchRequest{
			Query: query, Scope: scopeOf(request.Scope),
			PaginationKey:    request.PaginationKey,
			RetryUnavailable: isSet(request.RetryUnavailable),
		})
		if errors.Is(err, openingsearch.ErrInvalidPaginationKey) {
			s.Problem(r.Context(), w, problem.InvalidPaginationKeyError)
			return
		}
		if err != nil {
			s.InternalError(r.Context(), w, "search Openings", err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, openingsspec.SearchOpeningsResponse{
			Openings: result.Openings, NextPaginationKey: result.NextPaginationKey,
			UnavailableLocations: locations(s, result.Unavailable),
		})
	}
}

// SuggestOrgs asks tenants like Search (OPN-SRCH-007).
func SuggestOrgs(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request openingsspec.SuggestOpeningOrgsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		result, err := s.OpeningSearch.Suggest(r.Context(), openingsearch.SuggestRequest{
			Query: request.SuggestOpeningOrgsQuery, Scope: scopeOf(request.Scope),
			RetryUnavailable: isSet(request.RetryUnavailable),
		})
		if err != nil {
			s.InternalError(r.Context(), w, "suggest Opening Orgs", err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, openingsspec.SuggestOpeningOrgsResponse{
			Orgs: result.Orgs, UnavailableLocations: locations(s, result.Unavailable),
		})
	}
}

func isSet(flag *bool) bool { return flag != nil && *flag }

func scopeOf(scope *openingsspec.OpeningSearchScope) openingsspec.OpeningSearchScope {
	if scope == nil {
		return openingsspec.ScopeAll
	}
	return *scope
}

// locations names tenants as people read them; no response shows a tenant id
// of the search.
func locations(s *hubruntime.Server, tenants []directory.TenantID) []string {
	names := make([]string, 0, len(tenants))
	for _, tenant := range tenants {
		names = append(names, s.Countries.Location(string(tenant)))
	}
	return names
}
