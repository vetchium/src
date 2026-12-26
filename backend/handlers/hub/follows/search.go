package follows

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	hubspec "github.com/vetchium/src/typespec/hub"
	blocksspec "github.com/vetchium/src/typespec/hub/blocks"
	followsspec "github.com/vetchium/src/typespec/hub/follows"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/fanout"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
	"backend/internal/usersearch"
)

// SearchUsers finds Hub users in one region (PST-SRC-001 to PST-SRC-006).
// The viewer's own region reads this tenant's database; another region is
// asked through the local mesh relay with a 2-second deadline. The relation
// of the viewer to each match comes from this tenant in one statement.
func SearchUsers(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request followsspec.SearchUsersRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		if _, ok := s.Countries.Tenant(string(request.Region)); !ok {
			s.ValidationFailed(ctx, w, []string{"region"})
			return
		}
		identity, _ := middleware.HubIdentityFromContext(ctx)
		hubUser := dbvalue.FormatUUID(identity.UserDID)
		secret := s.CredentialSubkey("pagination")
		limit := request.EffectiveLimit()
		search := followsspec.PeerSearchUsersRequest{
			ViewerHubUserDID: hubspec.HubUserDID(hubUser),
			Query:            request.Query, Limit: limit,
		}
		if request.PaginationKey != nil {
			position, ok := usersearch.VerifyKey(
				secret, hubUser, request.Region, request.Query,
				*request.PaginationKey)
			if !ok {
				s.Problem(ctx, w, problem.InvalidPaginationKeyError)
				return
			}
			search.After = &position
		}
		viewerHandle, err := s.Queries.GetHubProfileViewer(ctx, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "read search viewer", err)
			return
		}
		search.ViewerHandle = hubspec.HubHandle(viewerHandle)

		var found followsspec.PeerSearchUsersResponse
		if string(request.Region) == s.TenantID {
			found, err = usersearch.Searcher{
				Queries: s.Queries, Pictures: s.PictureURLs,
			}.Search(ctx, search)
			if err != nil {
				s.InternalError(ctx, w, "search local users", err)
				return
			}
		} else {
			remote, cancel := context.WithTimeout(ctx, fanout.DefaultDeadline)
			outcome, err := s.Profiles.RelaySearchUsers(
				remote, followsspec.RelaySearchUsersRequest{
					Tenant: request.Region, Search: search,
				})
			cancel()
			if err != nil || outcome.Problem != nil {
				s.Problem(ctx, w, hubproblem.HubUserSearchUnavailableError)
				return
			}
			found = *outcome.Result
		}

		response, err := withRelationships(ctx, s, identity.UserDID, found)
		if err != nil {
			s.InternalError(ctx, w, "read search relationships", err)
			return
		}
		if found.HasMore && len(found.Users) > 0 {
			key, err := usersearch.SignKey(
				secret, hubUser, request.Region, request.Query,
				found.Users[len(found.Users)-1].Position)
			if err != nil {
				s.InternalError(ctx, w, "sign search key", err)
				return
			}
			response.NextPaginationKey = &key
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(ctx, w, http.StatusOK, response)
	}
}

// withRelationships joins the viewer's relationship rows to the matches. The
// DIDs stay here; the response carries none.
func withRelationships(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	found followsspec.PeerSearchUsersResponse,
) (followsspec.SearchUsersResponse, error) {
	response := followsspec.SearchUsersResponse{
		Users: make([]followsspec.SearchedUser, 0, len(found.Users)),
	}
	if len(found.Users) == 0 {
		return response, nil
	}
	dids := make([]pgtype.UUID, 0, len(found.Users))
	for _, user := range found.Users {
		did, err := dbvalue.ParseUUID(string(user.HubUserDID))
		if err != nil {
			return response, err
		}
		dids = append(dids, did)
	}
	rows, err := s.Queries.GetHubRelationshipStatesByDIDs(ctx,
		sqlc.GetHubRelationshipStatesByDIDsParams{
			ViewerHubUserDid: viewer, CandidateDids: dids,
		})
	if err != nil {
		return response, err
	}
	states := make(map[string]blocksspec.RelationshipState, len(rows))
	for _, row := range rows {
		state := blocksspec.RelationshipState{
			Follow:        blocksspec.FollowNone,
			Blocked:       row.Blocked,
			Muted:         row.Muted,
			BlockedByThem: row.BlockedByThem,
		}
		switch row.FollowState {
		case sqlc.VetchiumHubFollowStatePending:
			state.Follow = blocksspec.FollowPending
		case sqlc.VetchiumHubFollowStateFollowing:
			state.Follow = blocksspec.FollowFollowing
		}
		states[dbvalue.FormatUUID(row.RemoteHubUserDid)] = state
	}
	for _, user := range found.Users {
		state, ok := states[string(user.HubUserDID)]
		if !ok {
			state = blocksspec.RelationshipState{Follow: blocksspec.FollowNone}
		}
		response.Users = append(response.Users, followsspec.SearchedUser{
			Handle: user.Handle, Alias: user.Alias,
			DisplayName: common.DisplayName(user.DisplayName),
			PictureURL:  user.PictureURL, Relationship: state,
		})
	}
	return response, nil
}
