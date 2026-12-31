// Package follows serves Hub follows (agent-guides/posts.md, Follows). A
// follow is a durable command to the followed user's tenant; an unfollow and
// the list read only the caller's own tenant.
package follows

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	hubspec "github.com/vetchium/src/typespec/hub"
	followsspec "github.com/vetchium/src/typespec/hub/follows"
	operationspec "github.com/vetchium/src/typespec/hub/operations"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/handlers/hub/blocks"
	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	"backend/internal/hubfollows"
	"backend/internal/middleware"
	"backend/internal/shardtx"
)

const listPurpose = "hub:follows:list"

// rejection maps the stored problem of a failed follow command, or of a
// refused Prepare, to a problem the operation declares. Any other problem
// means the followed user's tenant could not decide, so the browser sees an
// unavailable region.
func rejection(body []byte) problem.Body {
	var details problem.Details
	if json.Unmarshal(body, &details) != nil {
		return hubproblem.HubFollowUnavailableError
	}
	switch details.Type {
	case hubproblem.HubFollowRefusedError.Type:
		return hubproblem.HubFollowRefusedError
	case hubproblem.HubFollowBlockedByYouError.Type:
		return hubproblem.HubFollowBlockedByYouError
	case hubproblem.HubFollowConflictError.Type:
		return hubproblem.HubFollowConflictError
	case hubproblem.HubFollowLimitReachedError.Type:
		return hubproblem.HubFollowLimitReachedError
	case problem.ValidationFailedError.Type:
		refused := problem.ValidationFailedError
		refused.Fields = details.Fields
		return refused
	default:
		return hubproblem.HubFollowUnavailableError
	}
}

// writeOutcome maps the outcome of the command to the contract: `204`, the
// stored problem, `202`, or an unavailable region.
func writeOutcome(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	outcome commands.Outcome,
) {
	ctx := r.Context()
	switch outcome.State {
	case commands.StateSucceeded:
		if isStale(outcome) {
			s.Problem(ctx, w, hubproblem.HubFollowConflictError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.Empty(ctx, w, http.StatusNoContent)
	case commands.StateFailed:
		s.Problem(ctx, w, rejection(outcome.Response.Body))
	case commands.StatePending:
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(ctx, w, http.StatusAccepted, operationspec.PendingOperation{
			OperationID: operationspec.OperationID(
				dbvalue.FormatUUID(outcome.OperationID)),
		})
	default:
		s.Problem(ctx, w, hubproblem.HubFollowUnavailableError)
	}
}

// limitProblem names which follow limit a refused Prepare reached: the cap of
// users followed, or the 24-hour count (PST-FOL-004). Both can hold; the cap
// is named first. The counts are read again here because Prepare refused in a
// transaction that stored nothing.
func limitProblem(
	ctx context.Context, s *hubruntime.Server, follower pgtype.UUID,
) problem.Body {
	following, err := s.Queries.CountHubFollowing(ctx, follower)
	if err != nil || following < hubfollows.MaxFollowing {
		return hubproblem.HubFollowLimitReachedProblem(hubproblem.HubFollowLimitDaily)
	}
	return hubproblem.HubFollowLimitReachedProblem(hubproblem.HubFollowLimitFollowing)
}

func isConflict(body []byte) bool {
	var details problem.Details
	return json.Unmarshal(body, &details) == nil &&
		details.Type == hubproblem.HubFollowConflictError.Type
}

// isStale reports a follow the followed user's tenant could not apply because
// its follower_seq is already at or above the one sent, and the follower is
// not following. It happens when the follower's copy was reaped while the
// followed user's row was not. The settle has raised the copy's follow_seq to
// the authority's, so a new attempt sends a higher one (PST-FOL-006).
func isStale(outcome commands.Outcome) bool {
	var result federationspec.HubFollowSetResult
	return outcome.State == commands.StateSucceeded &&
		json.Unmarshal(outcome.Response.Body, &result) == nil && !result.Following
}

// attemptKey is the idempotency key of one attempt. A stale attempt stores an
// operation, so the next one needs its own key; the keys derive from the
// request's key, so a replay of the request repeats the same attempts.
func attemptKey(key common.IdempotencyKey, attempt int) common.IdempotencyKey {
	if attempt <= 1 {
		return key
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", key, attempt)))
	return common.IdempotencyKey(fmt.Sprintf("retry%d-%x", attempt, sum))
}

// sendWithRetry sends a follow, and sends it again while the copy changed
// under it or the authority found the sequence stale, up to
// hubfollows.MaxFollowConflictRetries attempts in all (PST-FOL-003). send
// reads the copy's sequence afresh on every attempt.
func sendWithRetry(
	send func() (commands.Outcome, error),
) (commands.Outcome, error) {
	for attempt := 1; ; attempt++ {
		outcome, err := send()
		retry := isStale(outcome) || (outcome.State == commands.StateFailed &&
			isConflict(outcome.Response.Body))
		if err != nil || attempt >= hubfollows.MaxFollowConflictRetries || !retry {
			return outcome, err
		}
	}
}

func requestDigest(request followsspec.FollowUserRequest) []byte {
	sum := sha256.Sum256([]byte(request.User))
	return sum[:]
}

// copySeq reads the follow_seq and state of the caller's copy of followee;
// a missing copy reads as sequence 0 and none.
func copySeq(
	ctx context.Context, q sqlc.Querier, follower, followee pgtype.UUID,
) (int64, sqlc.VetchiumHubFollowState, error) {
	row, err := q.GetHubRelationshipCopy(ctx, sqlc.GetHubRelationshipCopyParams{
		LocalHubUserDid: follower, RemoteHubUserDid: followee,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, sqlc.VetchiumHubFollowStateNone, nil
	}
	return row.FollowSeq, row.FollowState, err
}

// Follow sends hub-follow-set to the followed user's tenant (PST-FOL-001).
// It answers 202 while the command is pending.
func Follow(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request followsspec.FollowUserRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		followee, ok := blocks.Resolve(s, w, r, request.User)
		if !ok {
			return
		}
		handle, err := blocks.OwnHandle(ctx, s, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "read follower handle", err)
			return
		}
		follower := hubfollows.User{
			DID: identity.UserDID, Handle: handle,
			CountryShardID: identity.CountryShardID,
		}
		aggregate := dbvalue.FormatUUID(follower.DID)
		// A replay returns its stored outcome, so only a new request is a no-op
		// when the user is already followed or pending.
		known, err := s.Commands.Known(ctx, federationspec.HubFollowSetKind,
			aggregate, key)
		if err != nil {
			s.InternalError(ctx, w, "find follow operation", err)
			return
		}
		if !known {
			_, state, err := copySeq(ctx, s.Queries, follower.DID, followee.DID)
			if err != nil {
				s.InternalError(ctx, w, "read relationship copy", err)
				return
			}
			if state == sqlc.VetchiumHubFollowStatePending ||
				state == sqlc.VetchiumHubFollowStateFollowing {
				s.Empty(ctx, w, http.StatusNoContent)
				return
			}
		}
		attempt := 0
		outcome, err := sendWithRetry(func() (commands.Outcome, error) {
			attempt++
			seq, _, err := copySeq(ctx, s.Queries, follower.DID, followee.DID)
			if err != nil {
				return commands.Outcome{}, err
			}
			seq++
			now := s.CurrentTime().UTC()
			return s.Commands.Send(ctx, commands.Request{
				Kind: federationspec.HubFollowSetKind,
				Authority: commands.Principal{
					Type: directoryspec.PrincipalHubUser, DID: followee.DID,
				},
				AggregateID: aggregate,
				Owner: commands.Owner{
					Type: commands.OwnerHubUser, ID: aggregate,
					CountryShardID: identity.CountryShardID,
				},
				IdempotencyKey: attemptKey(key, attempt),
				RequestDigest:  requestDigest(request),
				Payload:        hubfollows.Payload(follower, followee, seq),
				Prepare:        hubfollows.Prepare(s.TenantID, now, follower, followee, seq),
			})
		})
		if errors.Is(err, commands.ErrIdempotencyConflict) {
			s.Problem(ctx, w, problem.IdempotencyKeyConflictError)
			return
		}
		if err != nil {
			s.InternalError(ctx, w, "send hub-follow-set", err)
			return
		}
		if outcome.State == commands.StateFailed &&
			rejection(outcome.Response.Body).ProblemDetails().Type ==
				hubproblem.HubFollowLimitReachedError.Type {
			s.Problem(ctx, w, limitProblem(ctx, s, follower.DID))
			return
		}
		writeOutcome(s, w, r, outcome)
	}
}

// Unfollow ends the caller's follow (PST-FOL-007). It finds the user by the
// handle the copy stored first, so it needs no directory; only an alias, or
// an address no copy keeps, goes through the directory.
func Unfollow(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request followsspec.FollowUserRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		followee, err := s.Queries.GetHubRelationshipCopyByHandle(ctx,
			sqlc.GetHubRelationshipCopyByHandleParams{
				LocalHubUserDid: identity.UserDID, RemoteHandle: string(request.User),
			})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			resolved, ok := blocks.Resolve(s, w, r, request.User)
			if !ok {
				return
			}
			followee = resolved.DID
		case err != nil:
			s.InternalError(ctx, w, "read relationship copy", err)
			return
		}
		tx, err := shardtx.Begin(ctx, s.DB, identity.CountryShardID)
		if err != nil {
			s.InternalError(ctx, w, "begin unfollow", err)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := hubfollows.Unfollow(ctx, sqlc.New(tx), s.TenantID,
			identity.UserDID, followee); err != nil {
			s.InternalError(ctx, w, "unfollow", err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			s.InternalError(ctx, w, "commit unfollow", err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.Empty(ctx, w, http.StatusNoContent)
	}
}

func followState(state sqlc.VetchiumHubFollowState) followsspec.FollowState {
	if state == sqlc.VetchiumHubFollowStateFollowing {
		return followsspec.Following
	}
	return followsspec.Pending
}

// List returns the caller's follows, newest first, and how many they follow
// (PST-FOL-012). Only the caller reads it.
func List(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request followsspec.ListFollowingRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		hubUser := dbvalue.FormatUUID(identity.UserDID)
		before, beforeDID, ok := blocks.DecodeCursor(
			s, w, r, listPurpose, request.PaginationKey, hubUser)
		if !ok {
			return
		}
		limit := int(request.EffectiveLimit())
		rows, err := s.Queries.ListHubFollowing(ctx, sqlc.ListHubFollowingParams{
			LocalHubUserDid:  identity.UserDID,
			BeforeFollowedAt: before, BeforeRemoteHubUserDid: beforeDID,
			PageLimit: int32(limit + 1),
		})
		if err != nil {
			s.InternalError(ctx, w, "list following", err)
			return
		}
		count, err := s.Queries.CountHubFollowing(ctx, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "count following", err)
			return
		}
		response := followsspec.ListFollowingResponse{
			Users: []followsspec.FollowedUser{}, FollowingCount: count,
		}
		for index, row := range rows {
			if index == limit {
				last := rows[index-1]
				key, err := blocks.SignCursor(s, listPurpose, blocks.Cursor{
					HubUser: hubUser, At: last.FollowedAt.Time.UTC(),
					Other: dbvalue.FormatUUID(last.RemoteHubUserDid),
				})
				if err != nil {
					s.InternalError(ctx, w, "sign following key", err)
					return
				}
				response.NextPaginationKey = &key
				break
			}
			response.Users = append(response.Users, followsspec.FollowedUser{
				Handle:     hubspec.HubHandle(row.RemoteHandle),
				State:      followState(row.FollowState),
				FollowedAt: row.FollowedAt.Time.UTC(),
			})
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(ctx, w, http.StatusOK, response)
	}
}
