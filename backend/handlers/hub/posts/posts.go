// Package posts serves Hub timeline posts (agent-guides/posts.md, "Posts").
// The author's tenant holds the words. A read of another tenant's post goes
// through the local mesh relay and never keeps a copy (PST-OWN-003).
package posts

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
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	profilespec "github.com/vetchium/src/typespec/hub/profile"
	subscriptionspec "github.com/vetchium/src/typespec/hub/subscriptions"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/handlers/hub/blocks"
	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/hubfollows"
	"backend/internal/hubquotes"
	"backend/internal/middleware"
	"backend/internal/postid"
	"backend/internal/postread"
	"backend/internal/postwrite"
	"backend/internal/shardtx"
)

const listPurpose = "hub:posts:list"

// listCursor wraps the position key of the owner's tenant. The signature
// binds it to one owner, so a tampered or foreign key is refused here
// before any read.
type listCursor struct {
	Owner string `json:"owner"`
	Key   string `json:"key"`
}

// signKey signs the position key of another tenant for one list. scope
// names what the key may page: a purpose and a scope the browser cannot
// change, so a key never moves to another list.
func signKey(
	s *hubruntime.Server, purpose, scope string, key common.PaginationKey,
) (common.PaginationKey, error) {
	payload, err := json.Marshal(listCursor{Owner: scope, Key: string(key)})
	if err != nil {
		return "", err
	}
	return common.PaginationKey(credentials.SignValue(
		s.CredentialSubkey("pagination"), purpose, payload)), nil
}

func verifyKey(
	s *hubruntime.Server, purpose, scope string, key common.PaginationKey,
) (common.PaginationKey, bool) {
	payload, valid := credentials.VerifySignedValue(
		s.CredentialSubkey("pagination"), purpose, string(key))
	var c listCursor
	if !valid || json.Unmarshal(payload, &c) != nil || c.Owner != scope {
		return "", false
	}
	inner := common.PaginationKey(c.Key)
	return inner, common.IsPaginationKey(inner)
}

// listScope binds a signed key to one owner and one kind filter.
func listScope(ownerDID pgtype.UUID, kind *postsspec.PostKind) string {
	scope := dbvalue.FormatUUID(ownerDID)
	if kind != nil {
		scope += "/" + string(*kind)
	}
	return scope
}

func signListKey(
	s *hubruntime.Server, ownerDID pgtype.UUID, kind *postsspec.PostKind,
	key common.PaginationKey,
) (common.PaginationKey, error) {
	return signKey(s, listPurpose, listScope(ownerDID, kind), key)
}

func verifyListKey(
	s *hubruntime.Server, ownerDID pgtype.UUID, kind *postsspec.PostKind,
	key common.PaginationKey,
) (common.PaginationKey, bool) {
	return verifyKey(s, listPurpose, listScope(ownerDID, kind), key)
}

func reader(s *hubruntime.Server) postread.Reader {
	return postread.Reader{
		Queries: s.Queries, Pictures: s.PictureURLs, Images: s.ArticleImages,
	}
}

// entitledPlans lists the plans that create and edit top-level posts
// (PST-POS-001).
func entitledPlans() []string {
	plans := subscriptionspec.PlansAtOrAbove(subscriptionspec.SilverTier)
	oids := make([]string, 0, len(plans))
	for _, plan := range plans {
		oids = append(oids, string(plan))
	}
	return oids
}

func planRequired() problem.Body {
	return hubproblem.PlanRequiredError(subscriptionspec.SilverTier)
}

// allowReplies is the stored value for an optional request field; absent
// means true (PST-POS-004).
func allowReplies(value *bool) bool {
	return value == nil || *value
}

// Location is the author an address names, for the reads of another feature.
type Location struct {
	DID   pgtype.UUID
	Local bool
}

// Locate finds the author of address as the post reads do. A failure is
// reported as the notFound or unavailable problem of the caller's operation.
func Locate(
	ctx context.Context, s *hubruntime.Server,
	address profilespec.ProfileAddress, notFound, unavailable problem.Body,
) (Location, problem.Body) {
	target, details := resolveOwner(ctx, s, address, notFound, unavailable)
	return Location{DID: target.did, Local: target.local}, details
}

// MarkViewerState sets what only the viewer's tenant knows about posts:
// blocked_by_owner and viewer_repeated.
func MarkViewerState(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	posts []postsspec.Post,
) error {
	if err := markBlockedOwners(ctx, s, viewer, posts); err != nil {
		return err
	}
	return markViewerRepeats(ctx, s, viewer, posts)
}

// ownPost reads one live post of the caller after a write.
func ownPost(
	ctx context.Context, s *hubruntime.Server, did pgtype.UUID,
	id postsspec.PostID,
) (postsspec.Post, error) {
	found, err := reader(s).Get(ctx, did, did, []postsspec.PostID{id})
	if err != nil {
		return postsspec.Post{}, err
	}
	if len(found) != 1 {
		return postsspec.Post{}, errors.New("post missing after write")
	}
	return found[0], nil
}

func writePost(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request, status int,
	did pgtype.UUID, id postsspec.PostID,
) {
	post, err := ownPost(r.Context(), s, did, id)
	if err != nil {
		s.InternalError(r.Context(), w, "read written post", err)
		return
	}
	page := []postsspec.Post{post}
	if err := attachEmbeds(r.Context(), s, did, page, nil); err != nil {
		s.InternalError(r.Context(), w, "attach embeds", err)
		return
	}
	post = page[0]
	w.Header().Set("Cache-Control", "no-store")
	s.JSON(r.Context(), w, status, post)
}

// replayWindow is how long a create answers a repeat of its key with the
// first answer (PST-POS-001).
const replayWindow = 24 * time.Hour

// createdPost reads a new post in the transaction that wrote it, so the
// replay record holds the same post the first answer did.
func createdPost(
	ctx context.Context, s *hubruntime.Server, q *sqlc.Queries,
	did pgtype.UUID, id string,
) (postsspec.Post, error) {
	found, err := postread.Reader{Queries: q, Pictures: s.PictureURLs}.Get(
		ctx, did, did, []postsspec.PostID{postsspec.PostID(id)})
	if err != nil {
		return postsspec.Post{}, err
	}
	if len(found) != 1 {
		return postsspec.Post{}, errors.New("post missing after write")
	}
	return found[0], nil
}

// Create writes a top-level post. A repeat of the Idempotency-Key answers
// the first answer and writes nothing (PST-POS-001).
func Create(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.CreatePostRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		_, authorHandle, err := viewerFields(ctx, s, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "read author", err)
			return
		}
		handlerauth.RunIdempotent(
			s, w, r, identity.CountryShardID, "hub:posts:create", dbvalue.FormatUUID(identity.UserDID),
			key, request, s.CurrentTime().Add(replayWindow),
			func(q *sqlc.Queries) (
				handlerauth.Result[postsspec.Post], *handlerauth.Problem, error,
			) {
				if refusal, err := postwrite.UnknownTags(ctx, q, request.Tags); err != nil {
					return handlerauth.Result[postsspec.Post]{}, nil, err
				} else if refusal != nil {
					return handlerauth.Failure[postsspec.Post](refusal)
				}
				id, err := postid.New()
				if err != nil {
					return handlerauth.Result[postsspec.Post]{}, nil, err
				}
				since, capLimit := postwrite.Cap(s.CurrentTime())
				inserted, err := q.InsertHubPost(ctx, sqlc.InsertHubPostParams{
					Since: since, CapLimit: capLimit,
					PostID: id, Body: dbvalue.Text(request.Body),
					AllowReplies:     allowReplies(request.AllowReplies),
					TagOids:          postwrite.TagOIDs(request.Tags),
					AuthorHubUserDid: identity.UserDID,
					EntitledPlanOids: entitledPlans(),
					TenantID:         s.TenantID,
					IdempotencyKey:   dbvalue.Text(string(key)),
				})
				if err != nil {
					return handlerauth.Result[postsspec.Post]{}, nil, err
				}
				switch {
				case inserted.InsertedRows > 0:
				case inserted.CapReached:
					return handlerauth.Failure[postsspec.Post](
						hubproblem.HubPostLimitReachedError)
				case !inserted.UserActive:
					return handlerauth.AuthenticationFailure[postsspec.Post](
						hubproblem.AuthenticationRequiredError,
						hubauthn.BearerChallenge)
				default:
					return handlerauth.Failure[postsspec.Post](planRequired())
				}
				post, err := createdPost(ctx, s, q, identity.UserDID, id)
				if err != nil {
					return handlerauth.Result[postsspec.Post]{}, nil, err
				}
				if err := postwrite.AddOwnEntry(ctx, q, hubfollows.User{
					DID: identity.UserDID, Handle: string(authorHandle),
					CountryShardID: identity.CountryShardID,
				}, string(post.PostID), post.CreatedAt); err != nil {
					return handlerauth.Result[postsspec.Post]{}, nil, err
				}
				return handlerauth.Result[postsspec.Post]{
					Status: http.StatusCreated, Body: post,
				}, nil, nil
			})
	}
}

// editProblem names the reason an edit changed no row, in the order the
// guide lists: not live, window, revision, plan.
func editProblem(
	state sqlc.GetHubPostEditStateRow, revision int32,
) problem.Body {
	switch {
	case state.State == sqlc.VetchiumHubPostStateHidden:
		return hubproblem.ContentHiddenError
	case state.State != sqlc.VetchiumHubPostStateLive:
		return hubproblem.HubPostNotFoundError
	case !state.WindowOpen:
		return hubproblem.HubPostEditClosedError
	case state.Revision != revision:
		return hubproblem.HubPostConflictError
	case state.Kind == sqlc.VetchiumHubPostKindPost && !state.PlanEntitled:
		return planRequired()
	default:
		// A concurrent edit won between the statement and this read.
		return hubproblem.HubPostConflictError
	}
}

func Edit(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.EditPostRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		refusal, err := postwrite.UnknownTags(ctx, s.Queries, request.Tags)
		if err != nil {
			s.InternalError(ctx, w, "check post tags", err)
			return
		}
		if refusal != nil {
			s.Problem(ctx, w, refusal)
			return
		}
		row, err := handlerauth.Statement(ctx, s, identity.CountryShardID,
			func(q sqlc.Querier) (sqlc.EditHubPostRow, error) {
				return q.EditHubPost(ctx, sqlc.EditHubPostParams{
					PostID: string(request.PostID), AuthorHubUserDid: identity.UserDID,
					Revision: request.Revision, EntitledPlanOids: entitledPlans(),
					Body: dbvalue.Text(request.Body), TagOids: postwrite.TagOIDs(request.Tags),
					TenantID: s.TenantID,
				})
			})
		if err != nil {
			s.InternalError(ctx, w, "edit post", err)
			return
		}
		if row.UpdatedRows == 0 {
			state, err := s.Queries.GetHubPostEditState(
				ctx, sqlc.GetHubPostEditStateParams{
					EntitledPlanOids: entitledPlans(),
					PostID:           string(request.PostID),
					AuthorHubUserDid: identity.UserDID,
				},
			)
			if errors.Is(err, pgx.ErrNoRows) {
				s.Problem(ctx, w, hubproblem.HubPostNotFoundError)
				return
			}
			if err != nil {
				s.InternalError(ctx, w, "read post edit state", err)
				return
			}
			s.Problem(ctx, w, editProblem(state, request.Revision))
			return
		}
		writePost(s, w, r, http.StatusOK, identity.UserDID, request.PostID)
	}
}

func Remove(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.RemovePostRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		tx, err := shardtx.Begin(ctx, s.DB, identity.CountryShardID)
		if err != nil {
			s.InternalError(ctx, w, "begin post removal", err)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		q := sqlc.New(tx)
		// The lock holds the post live until the removal and its event commit.
		ref, err := q.GetHubPostQuoteRefForRemoval(
			ctx, sqlc.GetHubPostQuoteRefForRemovalParams{
				PostID: string(request.PostID), AuthorHubUserDid: identity.UserDID,
			})
		if errors.Is(err, pgx.ErrNoRows) {
			s.Problem(ctx, w, hubproblem.HubPostNotFoundError)
			return
		}
		if err != nil {
			s.InternalError(ctx, w, "lock post", err)
			return
		}
		row, err := q.RemoveHubPost(ctx, sqlc.RemoveHubPostParams{
			PostID: string(request.PostID), AuthorHubUserDid: identity.UserDID,
			TenantID: s.TenantID,
		})
		if err != nil {
			s.InternalError(ctx, w, "remove post", err)
			return
		}
		if row.RemovedRows == 0 {
			s.Problem(ctx, w, hubproblem.HubPostNotFoundError)
			return
		}
		// An Opening quote enqueues no event (PST-QTE-011).
		if ref.QuoteTargetType.Valid && ref.QuoteTargetType.VetchiumHubQuoteTargetType ==
			sqlc.VetchiumHubQuoteTargetTypeTimelinePost {
			if err := hubquotes.EnqueueUnquoted(ctx, q, hubquotes.Unquoted{
				TargetOwnerDID: ref.QuoteOwnerDid,
				TargetPostID:   ref.QuoteTargetID.String,
				QuotePostID:    string(request.PostID),
				QuoterDID:      identity.UserDID, Version: row.Version,
			}); err != nil {
				s.InternalError(ctx, w, "enqueue unquote", err)
				return
			}
		}
		if err := tx.Commit(ctx); err != nil {
			s.InternalError(ctx, w, "commit post removal", err)
			return
		}
		s.Empty(ctx, w, http.StatusNoContent)
	}
}

func SetReplies(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.SetPostRepliesRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		row, err := handlerauth.Statement(ctx, s, identity.CountryShardID,
			func(q sqlc.Querier) (sqlc.SetHubPostAllowRepliesRow, error) {
				return q.SetHubPostAllowReplies(ctx, sqlc.SetHubPostAllowRepliesParams{
					AllowReplies:     request.AllowReplies,
					PostID:           string(request.PostID),
					AuthorHubUserDid: identity.UserDID, TenantID: s.TenantID,
				})
			})
		if err != nil {
			s.InternalError(ctx, w, "set post replies", err)
			return
		}
		if row.UpdatedRows == 0 {
			refused, err := repliesRefusal(
				ctx, s, identity.UserDID, request.PostID)
			if err != nil {
				s.InternalError(ctx, w, "read refused post", err)
				return
			}
			s.Problem(ctx, w, refused)
			return
		}
		writePost(s, w, r, http.StatusOK, identity.UserDID, request.PostID)
	}
}

// repliesRefusal tells why set-replies changed nothing: the caller's post or
// Article is hidden (MOD-PST-007), or is not theirs to change.
func repliesRefusal(
	ctx context.Context, s *hubruntime.Server, did pgtype.UUID,
	id postsspec.PostID,
) (problem.Body, error) {
	rows, err := s.Queries.GetHubPostsByIDs(ctx, sqlc.GetHubPostsByIDsParams{
		AuthorHubUserDid: did, PostIds: []string{string(id)},
		IncludeHidden: true,
	})
	if err != nil {
		return nil, err
	}
	if len(rows) == 1 && rows[0].State == sqlc.VetchiumHubPostStateHidden {
		return hubproblem.ContentHiddenError, nil
	}
	return hubproblem.HubPostNotFoundError, nil
}

// owner is the user an address names and where this tenant reads from.
type owner struct {
	did   pgtype.UUID
	local bool
	// handle is the permanent handle when the address was one, else empty.
	handle string
	// tenantID routes this request's reads; countryShardID is what a row
	// stores (CS-TBL-004).
	tenantID       string
	countryShardID int32
}

// resolveOwner finds the post owner. A failure is reported as the
// notFound or unavailable problem the operation declares.
func resolveOwner(
	ctx context.Context, s *hubruntime.Server,
	address profilespec.ProfileAddress, notFound, unavailable problem.Body,
) (owner, problem.Body) {
	resolved, failure := blocks.Lookup(ctx, s, address)
	switch failure {
	case blocks.NotFound:
		return owner{}, notFound
	case blocks.Unavailable:
		return owner{}, unavailable
	}
	did, err := dbvalue.ParseUUID(string(resolved.HubUserDID))
	if err != nil {
		return owner{}, unavailable
	}
	target := owner{
		did: did, local: string(resolved.HomeTenantID) == s.TenantID,
		tenantID:       string(resolved.HomeTenantID),
		countryShardID: int32(resolved.CountryShardID),
	}
	if resolved.Kind == directoryspec.ProfileSlugKindHandle {
		target.handle = resolved.Slug
	}
	return target, nil
}

func viewerFields(
	ctx context.Context, s *hubruntime.Server, did pgtype.UUID,
) (hubspec.HubUserDID, hubspec.HubHandle, error) {
	handle, err := s.Queries.GetHubProfileViewer(ctx, did)
	if err != nil {
		return "", "", err
	}
	return hubspec.HubUserDID(dbvalue.FormatUUID(did)),
		hubspec.HubHandle(handle), nil
}

func List(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.ListPostsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		target, details := resolveOwner(
			ctx, s, request.Owner,
			hubproblem.ProfileNotFoundError, hubproblem.HubPostUnavailableError,
		)
		if details != nil {
			s.Problem(ctx, w, details)
			return
		}
		// A muted owner shows no posts and costs no remote call (PST-BLK-005).
		muted, err := s.Queries.HubUserMuteExists(
			ctx, sqlc.HubUserMuteExistsParams{
				MuterHubUserDid: identity.UserDID, MutedHubUserDid: target.did,
			},
		)
		if err != nil {
			s.InternalError(ctx, w, "read mute state", err)
			return
		}
		response := postsspec.ListPostsResponse{
			Posts: []postsspec.Post{}, Muted: muted,
		}
		if !muted {
			items, ownerHandle, details, err := fill(
				ctx, s, identity.UserDID, target, request, &response,
			)
			if err != nil {
				s.InternalError(ctx, w, "list posts", err)
				return
			}
			if details != nil {
				s.Problem(ctx, w, details)
				return
			}
			known, err := readListItems(
				ctx, s, identity.UserDID, target, ownerHandle, items, &response,
			)
			if err != nil {
				s.InternalError(ctx, w, "read listed posts", err)
				return
			}
			if err := attachEmbeds(ctx, s, identity.UserDID, response.Posts,
				known); err != nil {
				s.InternalError(ctx, w, "attach embeds", err)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(ctx, w, http.StatusOK, response)
	}
}

// fill reads one page of list items and sets the next key of response. It
// returns the items, the owner's permanent handle, and the problem to write,
// or an error for a failure that is not a declared problem.
func fill(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	target owner, request postsspec.ListPostsRequest,
	response *postsspec.ListPostsResponse,
) ([]postsspec.MeshPostListItem, hubspec.HubHandle, problem.Body, error) {
	if request.PaginationKey != nil {
		inner, valid := verifyListKey(
			s, target.did, request.Kind, *request.PaginationKey)
		if !valid {
			return nil, "", problem.InvalidPaginationKeyError, nil
		}
		request.PaginationKey = &inner
	}
	if target.local {
		page, next, err := reader(s).List(
			ctx, viewer, target.did, request.Kind, request.PaginationKey,
			request.EffectiveLimit(),
		)
		switch {
		case errors.Is(err, postread.ErrInvalidKey):
			return nil, "", problem.InvalidPaginationKeyError, nil
		case errors.Is(err, pgx.ErrNoRows):
			return nil, "", hubproblem.ProfileNotFoundError, nil
		case err != nil:
			return nil, "", nil, err
		}
		handle := hubspec.HubHandle(target.handle)
		if handle == "" {
			stored, err := s.Queries.GetHubProfileViewer(ctx, target.did)
			if err != nil {
				return nil, "", nil, err
			}
			handle = hubspec.HubHandle(stored)
		}
		return page, handle, nil, wrapNext(
			s, target.did, request.Kind, next, response)
	}
	viewerDID, viewerHandle, err := viewerFields(ctx, s, viewer)
	if err != nil {
		return nil, "", nil, err
	}
	outcome, err := s.Posts.List(ctx, postsspec.MeshListPostsRequest{
		OwnerHubUserDID:  hubspec.HubUserDID(dbvalue.FormatUUID(target.did)),
		ViewerHubUserDID: viewerDID, ViewerHandle: viewerHandle,
		Kind: request.Kind, PaginationKey: request.PaginationKey,
		Limit: request.Limit,
	})
	if err != nil {
		return nil, "", hubproblem.HubPostUnavailableError, nil
	}
	if outcome.Problem != nil {
		switch outcome.Problem.Type {
		case problem.InvalidPaginationKeyError.Type:
			return nil, "", problem.InvalidPaginationKeyError, nil
		case hubproblem.ProfileNotFoundError.Type:
			return nil, "", hubproblem.ProfileNotFoundError, nil
		default:
			return nil, "", hubproblem.HubPostUnavailableError, nil
		}
	}
	return outcome.List.Items, outcome.List.OwnerHandle, nil, wrapNext(
		s, target.did, request.Kind, outcome.List.NextPaginationKey, response)
}

// wrapNext signs the owner tenant's next key for the browser.
func wrapNext(
	s *hubruntime.Server, ownerDID pgtype.UUID, kind *postsspec.PostKind,
	next *common.PaginationKey, response *postsspec.ListPostsResponse,
) error {
	if next == nil {
		return nil
	}
	signed, err := signListKey(s, ownerDID, kind, *next)
	if err != nil {
		return err
	}
	response.NextPaginationKey = &signed
	return nil
}

func Get(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.GetPostRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		target, details := resolveOwner(
			ctx, s, request.Owner,
			hubproblem.HubPostNotFoundError, hubproblem.HubPostUnavailableError,
		)
		if details != nil {
			s.Problem(ctx, w, details)
			return
		}
		post, details, err := getOne(
			ctx, s, identity.UserDID, target, request.PostID,
		)
		if err != nil {
			s.InternalError(ctx, w, "get post", err)
			return
		}
		if details != nil {
			s.Problem(ctx, w, details)
			return
		}
		page := []postsspec.Post{post}
		if err := attachEmbeds(ctx, s, identity.UserDID, page,
			ownerKnown(target, page)); err != nil {
			s.InternalError(ctx, w, "attach embeds", err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(ctx, w, http.StatusOK, page[0])
	}
}

// ownerKnown names the owner of posts as already resolved: every post of one
// list or read has that owner.
func ownerKnown(target owner, posts []postsspec.Post) map[string]userLocation {
	if len(posts) == 0 {
		return nil
	}
	return map[string]userLocation{
		string(posts[0].Owner.Handle): {
			did:    hubspec.HubUserDID(dbvalue.FormatUUID(target.did)),
			tenant: directoryspec.TenantID(target.tenantID),
		},
	}
}

func getOne(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	target owner, id postsspec.PostID,
) (postsspec.Post, problem.Body, error) {
	if target.local {
		found, err := reader(s).Get(
			ctx, viewer, target.did, []postsspec.PostID{id})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && len(found) == 0) {
			return postsspec.Post{}, hubproblem.HubPostNotFoundError, nil
		}
		if err != nil {
			return postsspec.Post{}, nil, err
		}
		return found[0], nil, nil
	}
	viewerDID, viewerHandle, err := viewerFields(ctx, s, viewer)
	if err != nil {
		return postsspec.Post{}, nil, err
	}
	outcome, err := s.Posts.GetMany(ctx, postsspec.MeshGetManyPostsRequest{
		ViewerHubUserDID: viewerDID, ViewerHandle: viewerHandle,
		Posts: []postsspec.MeshPostReference{{
			OwnerHubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(target.did)),
			PostID:          id,
		}},
	})
	if err != nil || outcome.Problem != nil {
		return postsspec.Post{}, hubproblem.HubPostUnavailableError, nil
	}
	result := outcome.Results.Results[0]
	switch result.Status {
	case postsspec.MeshPostFound:
		return result.Post.Post, nil, nil
	case postsspec.MeshPostNotFound:
		return postsspec.Post{}, hubproblem.HubPostNotFoundError, nil
	default:
		return postsspec.Post{}, hubproblem.HubPostUnavailableError, nil
	}
}
