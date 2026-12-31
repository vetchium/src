package auth

import (
	"encoding/hex"
	"net/http"

	directoryspec "github.com/vetchium/src/typespec/directory"
	hubauth "github.com/vetchium/src/typespec/hub/auth"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/apiserver"
	hubruntime "backend/internal/hub"
)

// FindHubAccount names the tenant that a portal signs in to, before there is a
// session. It must not say whether the address has an account (CS-LOG-003): a
// known and an unknown address do the same work and differ only in which of
// two prepared tenants is answered. It logs no address, digest, or answer.
func FindHubAccount(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubauth.FindHubAccountRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		digest := s.DigestKey.HubAccountEmail(string(request.EmailAddress))
		tenants := s.Countries.TenantIDs()
		madeUp := tenants[s.DigestKey.MadeUpHubTenant(digest, len(tenants))]
		route, details, err := s.Directory.ResolveHubAccountEmail(
			r.Context(), directoryspec.ResolveHubAccountEmailRequest{
				EmailDigest: directoryspec.EmailDigest(hex.EncodeToString(digest)),
				DigestKeyID: directoryspec.DigestKeyID(s.DigestKey.ID()),
			},
		)
		tenantID := route.HomeTenantID
		switch {
		case err != nil:
			s.ErrorContext(r.Context(), "cannot look up a Hub account",
				"event", "account_lookup_unavailable", "error", err)
			s.Problem(r.Context(), w, problem.AccountLookupUnavailableError)
			return
		case details != nil && details.Type == coordinatorproblem.DirectoryEntryNotFoundError.Type:
			tenantID = madeUp
		case details != nil:
			s.ErrorContext(r.Context(), "cannot look up a Hub account",
				"event", "account_lookup_unavailable", "problem", details.Type)
			s.Problem(r.Context(), w, problem.AccountLookupUnavailableError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK,
			hubauth.FindHubAccountResponse{TenantID: tenantID})
	}
}
