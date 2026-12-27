// Package blocks serves one-way blocks and mutes between Hub users
// (agent-guides/posts.md, "Blocks and mutes"). The blocker's or muter's tenant
// holds the rows.
package blocks

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	blocksspec "github.com/vetchium/src/typespec/hub/blocks"
	profilespec "github.com/vetchium/src/typespec/hub/profile"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
	hubruntime "backend/internal/hub"
	"backend/internal/hubfollows"
	"backend/internal/middleware"
	"backend/internal/shardtx"
)

const (
	blocksPurpose = "hub:blocks:list"
	mutesPurpose  = "hub:mutes:list"
)

// target is the other user: the DID and permanent handle the row keeps, and
// the home tenant as the routing hint.
type target struct {
	did            pgtype.UUID
	handle         string
	countryShardID int32
}

// Failure tells why an address did not resolve.
type Failure int

const (
	Resolved Failure = iota
	NotFound
	Unavailable
)

// Lookup resolves an address through the global directory. Posts reuse it
// (PST-OWN-004).
func Lookup(
	ctx context.Context, s *hubruntime.Server, address profilespec.ProfileAddress,
) (directoryclient.ProfileSlugRoute, Failure) {
	resolved, details, err := s.Directory.ResolveProfileSlug(
		ctx, directoryspec.ResolveProfileSlugRequest{Slug: string(address)},
	)
	if err != nil {
		return resolved, Unavailable
	}
	if details != nil {
		if details.Type == coordinatorproblem.DirectoryEntryNotFoundError.Type {
			return resolved, NotFound
		}
		return resolved, Unavailable
	}
	return resolved, Resolved
}

// resolve finds the user an address names. It writes the problem and returns
// false when it cannot.
func resolve(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	address profilespec.ProfileAddress,
) (target, bool) {
	ctx := r.Context()
	resolved, failure := Lookup(ctx, s, address)
	switch failure {
	case NotFound:
		s.Problem(ctx, w, hubproblem.ProfileNotFoundError)
		return target{}, false
	case Unavailable:
		s.Problem(ctx, w, hubproblem.ProfileUnavailableError)
		return target{}, false
	}
	did, err := dbvalue.ParseUUID(string(resolved.HubUserDID))
	if err != nil {
		s.Problem(ctx, w, hubproblem.ProfileUnavailableError)
		return target{}, false
	}
	identity, _ := middleware.HubIdentityFromContext(ctx)
	if did == identity.UserDID {
		s.ValidationFailed(ctx, w, []string{"user"})
		return target{}, false
	}
	handle := resolved.Slug
	if resolved.Kind != directoryspec.ProfileSlugKindHandle {
		// An alias can change; the row keeps the permanent handle.
		var ok bool
		if handle, ok = permanentHandle(s, w, r, identity, address); !ok {
			return target{}, false
		}
	}
	return target{
		did: did, handle: handle,
		countryShardID: int32(resolved.CountryShardID),
	}, true
}

// permanentHandle reads the profile through the profile relay, which checks
// the viewer and finds the owner's tenant.
func permanentHandle(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	identity middleware.HubIdentity, address profilespec.ProfileAddress,
) (string, bool) {
	ctx := r.Context()
	viewer, err := s.Queries.GetHubProfileViewer(ctx, identity.UserDID)
	if err != nil {
		s.InternalError(ctx, w, "read block viewer", err)
		return "", false
	}
	outcome, err := s.Profiles.RelayRead(
		ctx, profilespec.RelayReadProfileRequest{
			ViewerHubUserDID: hubspec.HubUserDID(
				dbvalue.FormatUUID(identity.UserDID),
			),
			ViewerHandle: hubspec.HubHandle(viewer),
			Address:      address,
		},
	)
	if err != nil || (outcome.Profile == nil && outcome.Problem == nil) {
		s.Problem(ctx, w, hubproblem.ProfileUnavailableError)
		return "", false
	}
	if outcome.Problem != nil {
		if outcome.Problem.Type == hubproblem.ProfileNotFoundError.Type {
			s.Problem(ctx, w, hubproblem.ProfileNotFoundError)
		} else {
			s.Problem(ctx, w, hubproblem.ProfileUnavailableError)
		}
		return "", false
	}
	return string(outcome.Profile.Handle), true
}

// Resolve finds the user an address names for another feature (follows). It
// writes the problem and returns false when it cannot.
func Resolve(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	address profilespec.ProfileAddress,
) (hubfollows.User, bool) {
	other, ok := resolve(s, w, r, address)
	return hubfollows.User{
		DID: other.did, Handle: other.handle,
		CountryShardID: other.countryShardID,
	}, ok
}

// OwnHandle reads the permanent handle of the signed-in user.
func OwnHandle(
	ctx context.Context, s *hubruntime.Server, did pgtype.UUID,
) (string, error) {
	return s.Queries.GetHubProfileViewer(ctx, did)
}

// inTx runs one change in one transaction, so a block or mute and the follow
// it ends commit together.
func inTx(
	ctx context.Context, s *hubruntime.Server, countryShardID int32,
	run func(*sqlc.Queries) error,
) error {
	tx, err := shardtx.Begin(ctx, s.DB, countryShardID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := run(sqlc.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// change is the shared shape of block and mute: decode, resolve, run the
// change and its audit and follow effects in one transaction, and answer 204.
func change(
	s *hubruntime.Server,
	run func(context.Context, *sqlc.Queries, hubfollows.User, target) error,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request blocksspec.BlockUserRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		other, ok := resolve(s, w, r, request.User)
		if !ok {
			return
		}
		handle, err := OwnHandle(ctx, s, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "read own handle", err)
			return
		}
		me := hubfollows.User{
			DID: identity.UserDID, Handle: handle,
			CountryShardID: identity.CountryShardID,
		}
		if err := inTx(ctx, s, identity.CountryShardID, func(q *sqlc.Queries) error {
			return run(ctx, q, me, other)
		}); err != nil {
			s.InternalError(ctx, w, "change Hub user block", err)
			return
		}
		s.Empty(ctx, w, http.StatusNoContent)
	}
}

func (t target) user() hubfollows.User {
	return hubfollows.User{
		DID: t.did, Handle: t.handle, CountryShardID: t.countryShardID,
	}
}

// Block blocks a user and ends the follows between the two (PST-REL-005).
func Block(s *hubruntime.Server) http.HandlerFunc {
	return change(s, func(
		ctx context.Context, q *sqlc.Queries, me hubfollows.User, t target,
	) error {
		_, err := hubfollows.Block(ctx, q, s.TenantID, "", me, t.user())
		return err
	})
}

// Unblock and Unmute first look for a row that keeps the address as its
// handle. Such a removal needs no directory, so it works while the directory
// or the other tenant is down. An alias, or an address no row keeps, goes
// through the directory.
func Unblock(s *hubruntime.Server) http.HandlerFunc {
	return removal(s,
		func(ctx context.Context, me pgtype.UUID, handle string) (pgtype.UUID, error) {
			return s.Queries.GetHubUserBlockByHandle(ctx, sqlc.GetHubUserBlockByHandleParams{
				BlockerHubUserDid: me, BlockedHandle: handle,
			})
		},
		func(ctx context.Context, q *sqlc.Queries, me hubfollows.User, other pgtype.UUID) error {
			_, err := hubfollows.Unblock(ctx, q, s.TenantID, "", me,
				hubfollows.User{DID: other})
			return err
		})
}

// Mute mutes a user and ends the muter's follow (PST-REL-012).
func Mute(s *hubruntime.Server) http.HandlerFunc {
	return change(s, func(
		ctx context.Context, q *sqlc.Queries, me hubfollows.User, t target,
	) error {
		_, err := hubfollows.Mute(ctx, q, s.TenantID, "", me, t.user())
		return err
	})
}

func Unmute(s *hubruntime.Server) http.HandlerFunc {
	return removal(s,
		func(ctx context.Context, me pgtype.UUID, handle string) (pgtype.UUID, error) {
			return s.Queries.GetHubUserMuteByHandle(ctx, sqlc.GetHubUserMuteByHandleParams{
				MuterHubUserDid: me, MutedHandle: handle,
			})
		},
		func(ctx context.Context, q *sqlc.Queries, me hubfollows.User, other pgtype.UUID) error {
			_, err := q.DeleteHubUserMute(ctx, sqlc.DeleteHubUserMuteParams{
				MuterHubUserDid: me.DID, MutedHubUserDid: other,
				TenantID: s.TenantID,
			})
			return err
		})
}

// removal is the shape of unblock and unmute. find reads the DID of a row
// that keeps the address as its handle.
func removal(
	s *hubruntime.Server,
	find func(context.Context, pgtype.UUID, string) (pgtype.UUID, error),
	run func(context.Context, *sqlc.Queries, hubfollows.User, pgtype.UUID) error,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request blocksspec.BlockUserRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		other, err := find(ctx, identity.UserDID, string(request.User))
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			resolved, ok := resolve(s, w, r, request.User)
			if !ok {
				return
			}
			other = resolved.did
		case err != nil:
			s.InternalError(ctx, w, "read Hub user block", err)
			return
		}
		handle, err := OwnHandle(ctx, s, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "read own handle", err)
			return
		}
		me := hubfollows.User{
			DID: identity.UserDID, Handle: handle,
			CountryShardID: identity.CountryShardID,
		}
		if err := inTx(ctx, s, identity.CountryShardID, func(q *sqlc.Queries) error {
			return run(ctx, q, me, other)
		}); err != nil {
			s.InternalError(ctx, w, "change Hub user block", err)
			return
		}
		s.Empty(ctx, w, http.StatusNoContent)
	}
}

// State tells the caller's relationship with one user from the caller's own
// tenant: the follow copy, the block, the mute, and whether the other user
// blocked the caller (PST-REL-009). A refused follow reads as none.
func State(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request blocksspec.BlockUserRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		other, ok := resolve(s, w, r, request.User)
		if !ok {
			return
		}
		blocked, err := s.Queries.HubUserBlockExists(
			ctx, sqlc.HubUserBlockExistsParams{
				BlockerHubUserDid: identity.UserDID, BlockedHubUserDid: other.did,
			},
		)
		if err != nil {
			s.InternalError(ctx, w, "read block state", err)
			return
		}
		muted, err := s.Queries.HubUserMuteExists(
			ctx, sqlc.HubUserMuteExistsParams{
				MuterHubUserDid: identity.UserDID, MutedHubUserDid: other.did,
			},
		)
		if err != nil {
			s.InternalError(ctx, w, "read mute state", err)
			return
		}
		state := blocksspec.RelationshipState{
			Follow: blocksspec.FollowNone, Blocked: blocked, Muted: muted,
		}
		copyRow, err := s.Queries.GetHubRelationshipCopy(
			ctx, sqlc.GetHubRelationshipCopyParams{
				LocalHubUserDid: identity.UserDID, RemoteHubUserDid: other.did,
			},
		)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			s.InternalError(ctx, w, "read relationship copy", err)
			return
		default:
			state.BlockedByThem = copyRow.BlockedByRemote
			switch copyRow.FollowState {
			case sqlc.VetchiumHubFollowStatePending:
				state.Follow = blocksspec.FollowPending
			case sqlc.VetchiumHubFollowStateFollowing:
				state.Follow = blocksspec.FollowFollowing
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(ctx, w, http.StatusOK, state)
	}
}

// Cursor positions a page; the signature binds it to one user and list.
type Cursor struct {
	HubUser string    `json:"hub_user"`
	At      time.Time `json:"at"`
	Other   string    `json:"other"`
}

// SignCursor binds a page position to one user and list.
func SignCursor(
	s *hubruntime.Server, purpose string, c Cursor,
) (common.PaginationKey, error) {
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return common.PaginationKey(credentials.SignValue(
		s.CredentialSubkey("pagination"), purpose, payload)), nil
}

func verify(
	s *hubruntime.Server, purpose string, key common.PaginationKey,
	hubUser string,
) (Cursor, pgtype.UUID, bool) {
	payload, valid := credentials.VerifySignedValue(
		s.CredentialSubkey("pagination"), purpose, string(key))
	var c Cursor
	if !valid || json.Unmarshal(payload, &c) != nil || c.HubUser != hubUser {
		return Cursor{}, pgtype.UUID{}, false
	}
	other, err := dbvalue.ParseUUID(c.Other)
	if err != nil {
		return Cursor{}, pgtype.UUID{}, false
	}
	return c, other, true
}

// DecodeCursor decodes the cursor of a list request. It writes the problem and
// returns false for a key this user did not get from this list.
func DecodeCursor(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	purpose string, key *common.PaginationKey, hubUser string,
) (pgtype.Timestamptz, pgtype.UUID, bool) {
	if key == nil {
		return pgtype.Timestamptz{}, pgtype.UUID{}, true
	}
	c, other, ok := verify(s, purpose, *key, hubUser)
	if !ok {
		s.Problem(r.Context(), w, problem.InvalidPaginationKeyError)
		return pgtype.Timestamptz{}, pgtype.UUID{}, false
	}
	return dbvalue.Timestamp(c.At), other, true
}

func ListBlocks(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request blocksspec.ListBlockedUsersRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.HubIdentityFromContext(r.Context())
		hubUser := dbvalue.FormatUUID(identity.UserDID)
		before, beforeDID, ok := DecodeCursor(
			s, w, r, blocksPurpose, request.PaginationKey, hubUser)
		if !ok {
			return
		}
		limit := int(request.EffectiveLimit())
		rows, err := s.Queries.ListHubUserBlocks(
			r.Context(), sqlc.ListHubUserBlocksParams{
				BlockerHubUserDid: identity.UserDID,
				BeforeCreatedAt:   before, BeforeBlockedHubUserDid: beforeDID,
				PageLimit: int32(limit + 1),
			},
		)
		if err != nil {
			s.InternalError(r.Context(), w, "list blocks", err)
			return
		}
		response := blocksspec.ListBlockedUsersResponse{
			Users: []blocksspec.BlockedUser{},
		}
		for index, row := range rows {
			if index == limit {
				last := rows[index-1]
				key, err := SignCursor(s, blocksPurpose, Cursor{
					HubUser: hubUser, At: last.CreatedAt.Time.UTC(),
					Other: dbvalue.FormatUUID(last.BlockedHubUserDid),
				})
				if err != nil {
					s.InternalError(r.Context(), w, "sign blocks key", err)
					return
				}
				response.NextPaginationKey = &key
				break
			}
			response.Users = append(response.Users, blocksspec.BlockedUser{
				Handle:    hubspec.HubHandle(row.BlockedHandle),
				CreatedAt: row.CreatedAt.Time.UTC(),
			})
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, response)
	}
}

func ListMutes(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request blocksspec.ListMutedUsersRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.HubIdentityFromContext(r.Context())
		hubUser := dbvalue.FormatUUID(identity.UserDID)
		before, beforeDID, ok := DecodeCursor(
			s, w, r, mutesPurpose, request.PaginationKey, hubUser)
		if !ok {
			return
		}
		limit := int(request.EffectiveLimit())
		rows, err := s.Queries.ListHubUserMutes(
			r.Context(), sqlc.ListHubUserMutesParams{
				MuterHubUserDid: identity.UserDID,
				BeforeCreatedAt: before, BeforeMutedHubUserDid: beforeDID,
				PageLimit: int32(limit + 1),
			},
		)
		if err != nil {
			s.InternalError(r.Context(), w, "list mutes", err)
			return
		}
		response := blocksspec.ListMutedUsersResponse{
			Users: []blocksspec.MutedUser{},
		}
		for index, row := range rows {
			if index == limit {
				last := rows[index-1]
				key, err := SignCursor(s, mutesPurpose, Cursor{
					HubUser: hubUser, At: last.CreatedAt.Time.UTC(),
					Other: dbvalue.FormatUUID(last.MutedHubUserDid),
				})
				if err != nil {
					s.InternalError(r.Context(), w, "sign mutes key", err)
					return
				}
				response.NextPaginationKey = &key
				break
			}
			response.Users = append(response.Users, blocksspec.MutedUser{
				Handle:    hubspec.HubHandle(row.MutedHandle),
				CreatedAt: row.CreatedAt.Time.UTC(),
			})
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, response)
	}
}
