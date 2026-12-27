package auth

import (
	"net/http"

	directoryspec "github.com/vetchium/src/typespec/directory"
	orgsauth "github.com/vetchium/src/typespec/orgs/auth"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"
	orgsproblem "github.com/vetchium/src/typespec/problem/orgs"

	"backend/internal/apiserver"
	orgsruntime "backend/internal/orgs"
)

// FindOrg names the tenant that a portal signs in to for a domain, before
// there is a session (CS-LOG-004).
func FindOrg(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request orgsauth.FindOrgRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		route, details, err := s.Directory.ResolveOrgSignInDomain(
			r.Context(), directoryspec.ResolveOrgDomainRequest{Domain: request.Domain},
		)
		switch {
		case err != nil:
			s.ErrorContext(r.Context(), "cannot look up an Org",
				"event", "account_lookup_unavailable", "error", err)
			s.Problem(r.Context(), w, problem.AccountLookupUnavailableError)
		case details != nil && details.Type == coordinatorproblem.DirectoryEntryNotFoundError.Type:
			s.Problem(r.Context(), w, orgsproblem.DomainUnknownError)
		case details != nil:
			s.ErrorContext(r.Context(), "cannot look up an Org",
				"event", "account_lookup_unavailable", "problem", details.Type)
			s.Problem(r.Context(), w, problem.AccountLookupUnavailableError)
		default:
			w.Header().Set("Cache-Control", "no-store")
			s.JSON(r.Context(), w, http.StatusOK,
				orgsauth.FindOrgResponse{TenantID: route.HomeTenantID})
		}
	}
}
