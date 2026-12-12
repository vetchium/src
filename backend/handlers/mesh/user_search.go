package mesh

import (
	"net/http"

	followsspec "github.com/vetchium/src/typespec/hub/follows"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/meshapi"
	"backend/internal/usersearch"
)

func userSearcher(s *meshapi.Server) usersearch.Searcher {
	return usersearch.Searcher{Queries: s.Queries, Pictures: s.Pictures}
}

// RelaySearchUsers answers a local hub-api that searches the Hub users of
// the named tenant (PST-SRC-005): this tenant's from its database, another's
// through its peer listener. A tenant that does not answer is
// `hub-user-search-unavailable`.
func RelaySearchUsers(s *meshapi.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authenticateRelay(s.Runtime, w, r, s.Credential) {
			return
		}
		var request followsspec.RelaySearchUsersRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		if !relayViewer(s, w, r,
			request.Search.ViewerHubUserDID, request.Search.ViewerHandle) {
			return
		}
		var result followsspec.PeerSearchUsersResponse
		if string(request.Tenant) == s.TenantID {
			local, err := userSearcher(s).Search(r.Context(), request.Search)
			if err != nil {
				s.InternalError(r.Context(), w, "search local users", err)
				return
			}
			result = local
		} else {
			outcome, err := s.Profiles.PeerSearchUsers(
				r.Context(), request.Tenant, request.Search)
			if err != nil || outcome.Problem != nil {
				s.Problem(r.Context(), w, hubproblem.HubUserSearchUnavailableError)
				return
			}
			result = *outcome.Result
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, result)
	}
}

// PeerSearchUsers answers another tenant's user search after verifying that
// the calling tenant homes the viewer (PST-RD-003). It searches only the
// users it homes.
func PeerSearchUsers(s *meshapi.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request followsspec.PeerSearchUsersRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		if !peerViewer(s, w, r, request.ViewerHubUserDID, request.ViewerHandle) {
			return
		}
		result, err := userSearcher(s).Search(r.Context(), request)
		if err != nil {
			s.InternalError(r.Context(), w, "search local users", err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, result)
	}
}
