package posts

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	postsspec "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/hubrepeats"
	"backend/internal/middleware"
	"backend/internal/postid"
)

const repeatOperation = "hub:posts:repeat"

// Repeat repeats a live post or quote post to the caller's followers. Every
// plan repeats (PST-RPT-001). The original is read from its owner's tenant
// before the transaction, so a refused Repeat writes nothing; the insert, the
// audit event, and the hub-post-repeated event then commit together
// (PST-RPT-004). A Repeat the caller already holds answers `200` with its ID.
func Repeat(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.RepeatPostRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		binding := dbvalue.FormatUUID(identity.UserDID)
		_, repeaterHandle, err := viewerFields(ctx, s, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "read repeater", err)
			return
		}
		// A replay answers from the record, so it skips the original's read
		// and does not depend on the owner's tenant.
		replay, err := handlerauth.Recorded(ctx, s, repeatOperation, binding, key)
		if err != nil {
			s.InternalError(ctx, w, "read repeat replay", err)
			return
		}
		var target quoteTarget
		if !replay {
			var details problem.Body
			target, details, err = readTimelineTarget(
				ctx, s, identity.UserDID, repeaterHandle, postsspec.QuoteTarget{
					Type:  postsspec.QuoteTargetTimelinePost,
					Owner: request.Owner, PostID: request.PostID,
				}, true)
			if err != nil {
				s.InternalError(ctx, w, "read repeat target", err)
				return
			}
			if details != nil {
				s.Problem(ctx, w, details)
				return
			}
		}
		handlerauth.RunIdempotent(
			s, w, r, repeatOperation, binding, key, request,
			s.CurrentTime().Add(replayWindow),
			func(q *sqlc.Queries) (
				handlerauth.Result[postsspec.RepeatPostResponse], *handlerauth.Problem, error,
			) {
				if target.id == "" {
					// The record expired after the replay check.
					return handlerauth.Result[postsspec.RepeatPostResponse]{}, nil,
						errors.New("repeat target not read")
				}
				existing := func() (handlerauth.Result[postsspec.RepeatPostResponse], bool, error) {
					live, err := q.GetHubLiveRepeat(ctx, sqlc.GetHubLiveRepeatParams{
						AuthorHubUserDid: identity.UserDID, QuoteTargetID: target.id,
					})
					if errors.Is(err, pgx.ErrNoRows) {
						return handlerauth.Result[postsspec.RepeatPostResponse]{}, false, nil
					}
					if err != nil {
						return handlerauth.Result[postsspec.RepeatPostResponse]{}, false, err
					}
					return handlerauth.Result[postsspec.RepeatPostResponse]{
						Status: http.StatusOK,
						Body: postsspec.RepeatPostResponse{
							RepeatPostID: postsspec.PostID(live.PostID),
						},
					}, true, nil
				}
				// The existing Repeat is read under the lock and before the
				// cap: a concurrent Repeat of the same post, with another key,
				// has then committed, and the cap must not refuse it.
				refused, err := lockPoster(ctx, q, identity.UserDID)
				if err != nil || refused != nil {
					return handlerauth.Result[postsspec.RepeatPostResponse]{}, refused, err
				}
				if result, found, err := existing(); err != nil || found {
					return result, nil, err
				}
				refused, err = checkPostCap(ctx, s, q, identity.UserDID)
				if err != nil || refused != nil {
					return handlerauth.Result[postsspec.RepeatPostResponse]{}, refused, err
				}
				id, err := postid.New()
				if err != nil {
					return handlerauth.Result[postsspec.RepeatPostResponse]{}, nil, err
				}
				inserted, err := q.InsertHubRepeatPost(ctx, sqlc.InsertHubRepeatPostParams{
					PostID: id, QuoteOwnerDid: target.did,
					QuoteOwnerAddress:  target.address,
					QuoteOwnerTenantID: target.tenantID, QuoteTargetID: target.id,
					AuthorHubUserDid: identity.UserDID, TenantID: s.TenantID,
					IdempotencyKey: dbvalue.Text(string(key)),
				})
				if err != nil {
					return handlerauth.Result[postsspec.RepeatPostResponse]{}, nil, err
				}
				if inserted.InsertedRows == 0 {
					// The unique index refused a Repeat that a concurrent
					// request wrote first.
					if result, found, err := existing(); err != nil || found {
						return result, nil, err
					}
					return handlerauth.AuthenticationFailure[postsspec.RepeatPostResponse](
						hubproblem.AuthenticationRequiredError,
						hubauthn.BearerChallenge)
				}
				if err := hubrepeats.EnqueueRepeated(ctx, q, hubrepeats.Repeated{
					OriginalOwnerDID: target.ownerDID, OriginalPostID: target.id,
					RepeatPostID: id, RepeaterDID: identity.UserDID,
					RepeaterHandle: string(repeaterHandle),
					CreatedAt:      s.CurrentTime(), Version: inserted.Version,
				}); err != nil {
					return handlerauth.Result[postsspec.RepeatPostResponse]{}, nil, err
				}
				return handlerauth.Result[postsspec.RepeatPostResponse]{
					Status: http.StatusCreated,
					Body:   postsspec.RepeatPostResponse{RepeatPostID: postsspec.PostID(id)},
				}, nil, nil
			})
	}
}

// UndoRepeat removes the caller's live Repeat of a post and tells the
// original owner's tenant, in one transaction (PST-RPT-005). Without a live
// Repeat it answers `204` and changes nothing.
func UndoRepeat(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.UndoRepeatRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		tx, err := s.DB.Begin(ctx)
		if err != nil {
			s.InternalError(ctx, w, "begin undo repeat", err)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		q := sqlc.New(tx)
		removed, err := q.RemoveHubRepeat(ctx, sqlc.RemoveHubRepeatParams{
			AuthorHubUserDid: identity.UserDID,
			QuoteTargetID:    string(request.PostID), TenantID: s.TenantID,
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			s.Empty(ctx, w, http.StatusNoContent)
			return
		case err != nil:
			s.InternalError(ctx, w, "remove repeat", err)
			return
		}
		if err := hubrepeats.EnqueueUnrepeated(ctx, q, hubrepeats.Unrepeated{
			OriginalOwnerDID: removed.QuoteOwnerDid,
			OriginalPostID:   string(request.PostID),
			RepeatPostID:     removed.PostID, RepeaterDID: identity.UserDID,
			Version: removed.Version,
		}); err != nil {
			s.InternalError(ctx, w, "enqueue unrepeat", err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			s.InternalError(ctx, w, "commit undo repeat", err)
			return
		}
		s.Empty(ctx, w, http.StatusNoContent)
	}
}

// markViewerRepeats sets viewer_repeated on posts from the viewer's own live
// Repeats, with one read for the page (PST-RPT-008).
func markViewerRepeats(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	posts []postsspec.Post,
) error {
	if len(posts) == 0 {
		return nil
	}
	ids := make([]string, len(posts))
	for index, post := range posts {
		ids[index] = string(post.PostID)
	}
	found, err := s.Queries.ListHubLiveRepeatTargets(ctx,
		sqlc.ListHubLiveRepeatTargetsParams{
			AuthorHubUserDid: viewer, TargetIds: ids,
		})
	if err != nil {
		return fmt.Errorf("read viewer repeats: %w", err)
	}
	repeated := make(map[string]bool, len(found))
	for _, id := range found {
		repeated[id] = true
	}
	for index := range posts {
		posts[index].ViewerRepeated = repeated[string(posts[index].PostID)]
	}
	return nil
}
