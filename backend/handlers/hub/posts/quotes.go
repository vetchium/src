package posts

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/fanout"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/hubfollows"
	"backend/internal/hubquotes"
	"backend/internal/middleware"
	"backend/internal/postid"
	"backend/internal/postread"
	"backend/internal/postwrite"
)

const (
	quotesPurpose        = "hub:posts:quotes"
	createQuoteOperation = "hub:posts:create-quote"
)

// quoteTarget is what CreateQuote resolved before it opens a transaction.
type quoteTarget struct {
	targetType sqlc.VetchiumHubQuoteTargetType
	// principalType, did, address, and countryShardID are the stored
	// reference.
	principalType  string
	did            pgtype.UUID
	address        string
	countryShardID int32
	id             string
	// embed is the target as the quoter's tenant read it.
	embed *postsspec.PostEmbed
	// ownerDID is the target post owner who gets the event; it is set only
	// for a timeline target.
	ownerDID pgtype.UUID
}

// ownTargetRefusal refuses a quote of the quoter's own post before any mesh
// call (PST-QTE-002).
func ownTargetRefusal(owner, quoter pgtype.UUID) problem.Body {
	if owner == quoter {
		return hubproblem.HubPostQuoteOwnPostError
	}
	return nil
}

// targetRefusal is the problem for an owner's block: a quote and a Repeat
// declare their own.
func targetRefusal(repeat bool) problem.Body {
	if repeat {
		return hubproblem.HubPostRepeatRefusedError
	}
	return hubproblem.HubPostQuoteRefusedError
}

// remoteTargetProblem maps a problem of the mesh read of a target. The mesh
// read answers a block as a quote refusal, which a Repeat declares as its
// own refusal.
func remoteTargetProblem(details *problem.Details, repeat bool) problem.Body {
	if repeat && details.Type == hubproblem.HubPostQuoteRefusedError.Type {
		return hubproblem.HubPostRepeatRefusedError
	}
	return remoteProblem(details,
		hubproblem.HubPostNotFoundError, hubproblem.HubPostQuoteRefusedError)
}

// readTimelineTarget reads the post to quote or repeat from its owner's tenant
// (PST-QTE-003, PST-RPT-003). A quote refuses the quoter's own post; a Repeat
// of an own post reads locally and checks no block. It returns the problem to
// write, or an error that is not a declared problem. refused is the problem
// for an owner's block.
func readTimelineTarget(
	ctx context.Context, s *hubruntime.Server, quoter pgtype.UUID,
	quoterHandle hubspec.HubHandle, request postsspec.QuoteTarget,
	repeat bool,
) (quoteTarget, problem.Body, error) {
	refused := targetRefusal(repeat)
	target, details := resolveOwner(
		ctx, s, request.Owner,
		hubproblem.HubPostNotFoundError, hubproblem.HubPostUnavailableError,
	)
	if details != nil {
		return quoteTarget{}, details, nil
	}
	if !repeat {
		if refusal := ownTargetRefusal(target.did, quoter); refusal != nil {
			return quoteTarget{}, refusal, nil
		}
	}
	var post postsspec.Post
	if target.local {
		var err error
		post, err = reader(s).QuoteTarget(
			ctx, target.did, string(request.PostID), quoter)
		switch {
		case errors.Is(err, postread.ErrPostNotFound),
			errors.Is(err, pgx.ErrNoRows):
			return quoteTarget{}, hubproblem.HubPostNotFoundError, nil
		case errors.Is(err, postread.ErrQuoteRefused):
			return quoteTarget{}, refused, nil
		case err != nil:
			return quoteTarget{}, nil, err
		}
	} else {
		outcome, err := s.Posts.ReadQuoteTarget(ctx,
			postsspec.MeshReadQuoteTargetRequest{
				OwnerHubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(target.did)),
				TargetPostID:    request.PostID,
				ViewerHubUserDID: hubspec.HubUserDID(
					dbvalue.FormatUUID(quoter)),
				ViewerHandle: quoterHandle,
			})
		if err != nil {
			return quoteTarget{}, hubproblem.HubPostUnavailableError, nil
		}
		if outcome.Problem != nil {
			return quoteTarget{}, remoteTargetProblem(outcome.Problem, repeat), nil
		}
		post = outcome.Value.Post
	}
	embedded := post.Embedded()
	return quoteTarget{
		targetType:    sqlc.VetchiumHubQuoteTargetTypeTimelinePost,
		principalType: "hub_user", did: target.did,
		address:        string(post.Owner.Handle),
		countryShardID: target.countryShardID, id: string(request.PostID),
		ownerDID: target.did,
		embed: &postsspec.PostEmbed{
			State: postsspec.EmbedPost, Post: &embedded,
		},
	}, nil, nil
}

// readOpeningTarget reads the published Opening to quote (PST-QTE-011).
func readOpeningTarget(
	ctx context.Context, s *hubruntime.Server, request postsspec.QuoteTarget,
) (quoteTarget, problem.Body, error) {
	org, details, err := s.Directory.ResolveOrgDomain(
		ctx, directoryspec.ResolveOrgDomainRequest{Domain: request.OrgDomain})
	if err != nil {
		return quoteTarget{}, hubproblem.HubPostUnavailableError, nil
	}
	if details != nil {
		if details.Type == coordinatorproblem.DirectoryEntryNotFoundError.Type {
			return quoteTarget{}, hubproblem.OpeningNotFoundError, nil
		}
		return quoteTarget{}, hubproblem.HubPostUnavailableError, nil
	}
	did, err := dbvalue.ParseUUID(string(org.OrgDID))
	if err != nil {
		return quoteTarget{}, hubproblem.HubPostUnavailableError, nil
	}
	opening, status := readOpening(ctx, s, request.OrgDomain, request.OpeningNumber)
	switch status {
	case openingGone:
		return quoteTarget{}, hubproblem.OpeningNotFoundError, nil
	case openingFailed:
		return quoteTarget{}, hubproblem.HubPostUnavailableError, nil
	}
	return quoteTarget{
		targetType:    sqlc.VetchiumHubQuoteTargetTypeOpening,
		principalType: "org", did: did, address: string(request.OrgDomain),
		countryShardID: int32(org.CountryShardID),
		id:             openingTargetID(request.OpeningNumber),
		embed: &postsspec.PostEmbed{
			State: postsspec.EmbedOpening, Opening: &opening,
		},
	}, nil, nil
}

// CreateQuote quotes a timeline post or a published Opening. Every plan
// quotes (PST-QTE-001). The target read comes first, so a refused quote
// writes nothing; the insert, the audit event, and the hub-post-quoted event
// then commit together (PST-QTE-004).
func CreateQuote(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.CreateQuoteRequest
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
		_, quoterHandle, err := viewerFields(ctx, s, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "read quoter", err)
			return
		}
		// A replay answers from the record, so it skips the target read and
		// does not depend on the target's tenant.
		replay, err := handlerauth.Recorded(
			ctx, s, createQuoteOperation, binding, key)
		if err != nil {
			s.InternalError(ctx, w, "read quote replay", err)
			return
		}
		var target quoteTarget
		if !replay {
			var details problem.Body
			if request.Target.Type == postsspec.QuoteTargetTimelinePost {
				target, details, err = readTimelineTarget(
					ctx, s, identity.UserDID, quoterHandle, request.Target, false)
			} else {
				target, details, err = readOpeningTarget(ctx, s, request.Target)
			}
			if err != nil {
				s.InternalError(ctx, w, "read quote target", err)
				return
			}
			if details != nil {
				s.Problem(ctx, w, details)
				return
			}
		}
		handlerauth.RunIdempotent(
			s, w, r, identity.CountryShardID, createQuoteOperation, binding, key, request,
			s.CurrentTime().Add(replayWindow),
			func(q *sqlc.Queries) (
				handlerauth.Result[postsspec.Post], *handlerauth.Problem, error,
			) {
				if target.id == "" {
					// The record expired after the replay check.
					return handlerauth.Result[postsspec.Post]{}, nil,
						errors.New("quote target not read")
				}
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
				inserted, err := q.InsertHubQuotePost(ctx, sqlc.InsertHubQuotePostParams{
					Since: since, CapLimit: capLimit, PostID: id, Body: dbvalue.Text(request.Body),
					AllowReplies: allowReplies(request.AllowReplies),
					TagOids:      postwrite.TagOIDs(request.Tags),
					QuoteTargetType: sqlc.NullVetchiumHubQuoteTargetType{
						VetchiumHubQuoteTargetType: target.targetType, Valid: true,
					},
					QuoteOwnerPrincipalType:  target.principalType,
					QuoteOwnerDid:            target.did,
					QuoteOwnerAddress:        target.address,
					QuoteOwnerCountryShardID: target.countryShardID,
					QuoteTargetID:            target.id,
					AuthorHubUserDid:         identity.UserDID,
					TenantID:                 s.TenantID,
					IdempotencyKey:           dbvalue.Text(string(key)),
				})
				if err != nil {
					return handlerauth.Result[postsspec.Post]{}, nil, err
				}
				if inserted.InsertedRows == 0 && inserted.CapReached {
					return handlerauth.Failure[postsspec.Post](
						hubproblem.HubPostLimitReachedError)
				}
				if inserted.InsertedRows == 0 {
					return handlerauth.AuthenticationFailure[postsspec.Post](
						hubproblem.AuthenticationRequiredError,
						hubauthn.BearerChallenge)
				}
				if target.ownerDID.Valid {
					if err := hubquotes.EnqueueQuoted(ctx, q, hubquotes.Quoted{
						TargetOwnerDID: target.ownerDID, TargetPostID: target.id,
						QuotePostID: id, QuoterDID: identity.UserDID,
						QuoterHandle: string(quoterHandle),
						CreatedAt:    s.CurrentTime(), Version: inserted.Version,
					}); err != nil {
						return handlerauth.Result[postsspec.Post]{}, nil, err
					}
				}
				post, err := createdPost(ctx, s, q, identity.UserDID, id)
				if err != nil {
					return handlerauth.Result[postsspec.Post]{}, nil, err
				}
				if err := postwrite.AddOwnEntry(ctx, q, hubfollows.User{
					DID: identity.UserDID, Handle: string(quoterHandle),
					CountryShardID: identity.CountryShardID,
				}, string(post.PostID), post.CreatedAt); err != nil {
					return handlerauth.Result[postsspec.Post]{}, nil, err
				}
				// The owner's tenant records the quote only after the event
				// arrives, so the embed comes from the read that allowed it.
				post.Embed = target.embed
				return handlerauth.Result[postsspec.Post]{
					Status: http.StatusCreated, Body: post,
				}, nil, nil
			})
	}
}

// quoteScope binds a signed key to one post of one owner.
func quoteScope(ownerDID pgtype.UUID, postID postsspec.PostID) string {
	return dbvalue.FormatUUID(ownerDID) + "/" + string(postID)
}

// readQuoteRefs reads one page of the quote index from the target owner's
// tenant.
func readQuoteRefs(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	target owner, request postsspec.ListQuotesRequest,
	key *common.PaginationKey,
) ([]postsspec.MeshQuoteReference, *common.PaginationKey, problem.Body, error) {
	if target.local {
		refs, next, err := reader(s).Quotes(ctx, target.did,
			string(request.PostID), key, request.EffectiveLimit())
		switch {
		case errors.Is(err, postread.ErrInvalidKey):
			return nil, nil, problem.InvalidPaginationKeyError, nil
		case errors.Is(err, postread.ErrPostNotFound):
			return nil, nil, hubproblem.HubPostNotFoundError, nil
		case err != nil:
			return nil, nil, nil, err
		}
		return refs, next, nil, nil
	}
	viewerDID, viewerHandle, err := viewerFields(ctx, s, viewer)
	if err != nil {
		return nil, nil, nil, err
	}
	outcome, err := s.Posts.ListQuotes(ctx, postsspec.MeshListQuotesRequest{
		OwnerHubUserDID:  hubspec.HubUserDID(dbvalue.FormatUUID(target.did)),
		PostID:           request.PostID,
		ViewerHubUserDID: viewerDID, ViewerHandle: viewerHandle,
		PaginationKey: key, Limit: request.Limit,
	})
	if err != nil {
		return nil, nil, hubproblem.HubPostUnavailableError, nil
	}
	if outcome.Problem != nil {
		return nil, nil, remoteProblem(outcome.Problem,
			problem.InvalidPaginationKeyError, hubproblem.HubPostNotFoundError), nil
	}
	return outcome.Value.Quotes, outcome.Value.NextPaginationKey, nil, nil
}

// dropMutedQuoters removes the quotes of users the viewer muted
// (PST-BLK-005).
func dropMutedQuoters(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	refs []postsspec.MeshQuoteReference,
) ([]postsspec.MeshQuoteReference, error) {
	candidates := make([]pgtype.UUID, 0, len(refs))
	for _, ref := range refs {
		did, err := dbvalue.ParseUUID(string(ref.QuoterHubUserDID))
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, did)
	}
	if len(candidates) == 0 {
		return refs, nil
	}
	found, err := s.Queries.HubUserMutedAny(ctx, sqlc.HubUserMutedAnyParams{
		MuterHubUserDid: viewer, CandidateDids: candidates,
	})
	if err != nil {
		return nil, err
	}
	muted := map[hubspec.HubUserDID]bool{}
	for _, did := range found {
		muted[hubspec.HubUserDID(dbvalue.FormatUUID(did))] = true
	}
	kept := make([]postsspec.MeshQuoteReference, 0, len(refs))
	for _, ref := range refs {
		if !muted[ref.QuoterHubUserDID] {
			kept = append(kept, ref)
		}
	}
	return kept, nil
}

// groupQuoteRefs groups the quote references by the tenant that holds each
// quoter's number now, so one slow region costs only its own quotes. unknown
// holds the references whose number the copy of the table does not know.
func groupQuoteRefs(
	refs []postsspec.MeshQuoteReference, tenantOf tenantOfNumber,
) (
	groups map[directoryspec.TenantID][]postsspec.MeshPostReference,
	unknown []postsspec.MeshPostReference,
) {
	groups = map[directoryspec.TenantID][]postsspec.MeshPostReference{}
	for _, ref := range refs {
		post := postsspec.MeshPostReference{
			OwnerHubUserDID: ref.QuoterHubUserDID, PostID: ref.QuotePostID,
		}
		tenant, ok := tenantOf(ref.QuoterCountryShardID)
		if !ok {
			unknown = append(unknown, post)
			continue
		}
		groups[tenant] = append(groups[tenant], post)
	}
	return groups, unknown
}

// regionRead is one region's answer to a get-many. unavailable is true when
// the relay could not read some owner, so the region's answer is partial.
type regionRead struct {
	found       map[postsspec.PostID]postsspec.Post
	notHomed    []postsspec.MeshPostReference
	unavailable bool
}

func readRegion(
	ctx context.Context, s *hubruntime.Server, viewerDID hubspec.HubUserDID,
	viewerHandle hubspec.HubHandle, refs []postsspec.MeshPostReference,
) (regionRead, error) {
	outcome, err := s.Posts.GetMany(ctx, postsspec.MeshGetManyPostsRequest{
		ViewerHubUserDID: viewerDID, ViewerHandle: viewerHandle, Posts: refs,
	})
	if err != nil {
		return regionRead{}, err
	}
	if outcome.Problem != nil {
		return regionRead{}, errors.New(outcome.Problem.Type)
	}
	read := regionRead{found: map[postsspec.PostID]postsspec.Post{}}
	for index, result := range outcome.Results.Results {
		switch result.Status {
		case postsspec.MeshPostFound:
			read.found[result.PostID] = result.Post.Post
		case postsspec.MeshPostNotHomed:
			read.notHomed = append(read.notHomed, refs[index])
		case postsspec.MeshPostUnavailable:
			read.unavailable = true
		}
	}
	return read, nil
}

// readQuotePosts reads the quote posts from the home tenant of each quoter in
// parallel (PST-QTE-012). A region that did not answer, or an owner the relay
// could not read, sets partial and its quotes stay out. A quoter that moved, or
// whose number is unknown, is read once more where the directory says.
func readQuotePosts(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	refs []postsspec.MeshQuoteReference,
) (map[postsspec.PostID]postsspec.Post, bool, error) {
	viewerDID, viewerHandle, err := viewerFields(ctx, s, viewer)
	if err != nil {
		return nil, false, err
	}
	partial := false
	posts := map[postsspec.PostID]postsspec.Post{}
	groups, moved := groupQuoteRefs(refs, s.Shards.Tenant)
	answers := fanout.Do(ctx, groups, func(
		ctx context.Context, _ directoryspec.TenantID,
		group []postsspec.MeshPostReference,
	) (regionRead, error) {
		return readRegion(ctx, s, viewerDID, viewerHandle, group)
	}, fanout.DefaultDeadline)
	for _, answer := range answers {
		if answer.Err != nil {
			partial = true
			continue
		}
		for id, post := range answer.Value.found {
			posts[id] = post
		}
		partial = partial || answer.Value.unavailable
		moved = append(moved, answer.Value.notHomed...)
	}
	if len(moved) == 0 {
		return posts, partial, nil
	}
	byDID := map[string]postsspec.MeshPostReference{}
	dids := make([]string, 0, len(moved))
	for _, ref := range moved {
		byDID[string(ref.OwnerHubUserDID)] = ref
		dids = append(dids, string(ref.OwnerHubUserDID))
	}
	retried, unresolved := fanout.Regroup(ctx, dids,
		func(ctx context.Context, did string) (string, error) {
			home, details, err := s.Directory.ResolvePrincipal(ctx,
				directoryspec.ResolvePrincipalRequest{
					PrincipalType: directoryspec.PrincipalHubUser,
					PrincipalDID:  directoryspec.PrincipalDID(did),
				})
			if err != nil || details != nil {
				return "", errors.New("principal not resolved")
			}
			return string(home.HomeTenantID), nil
		},
		func(ctx context.Context, _ string, group []string) (regionRead, error) {
			again := make([]postsspec.MeshPostReference, len(group))
			for index, did := range group {
				again[index] = byDID[did]
			}
			return readRegion(ctx, s, viewerDID, viewerHandle, again)
		}, fanout.DefaultDeadline)
	if len(unresolved) > 0 {
		partial = true
	}
	for _, answer := range retried {
		if answer.Err != nil {
			partial = true
			continue
		}
		for id, post := range answer.Value.found {
			posts[id] = post
		}
		// A quoter that is not homed twice stays unread.
		if len(answer.Value.notHomed) > 0 || answer.Value.unavailable {
			partial = true
		}
	}
	return posts, partial, nil
}

// ListQuotes lists the quote posts of a post (PST-QTE-012). The target
// owner's tenant gives the index and its pagination key; the quote posts come
// from each quoter's tenant.
func ListQuotes(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.ListQuotesRequest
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
		scope := quoteScope(target.did, request.PostID)
		var key *common.PaginationKey
		if request.PaginationKey != nil {
			inner, valid := verifyKey(s, quotesPurpose, scope, *request.PaginationKey)
			if !valid {
				s.Problem(ctx, w, problem.InvalidPaginationKeyError)
				return
			}
			key = &inner
		}
		refs, next, details, err := readQuoteRefs(
			ctx, s, identity.UserDID, target, request, key)
		if err != nil {
			s.InternalError(ctx, w, "read quote index", err)
			return
		}
		if details != nil {
			s.Problem(ctx, w, details)
			return
		}
		refs, err = dropMutedQuoters(ctx, s, identity.UserDID, refs)
		if err != nil {
			s.InternalError(ctx, w, "read muted quoters", err)
			return
		}
		response := postsspec.ListQuotesResponse{Posts: []postsspec.Post{}}
		if len(refs) > 0 {
			found, partial, err := readQuotePosts(ctx, s, identity.UserDID, refs)
			if err != nil {
				s.InternalError(ctx, w, "read quote posts", err)
				return
			}
			response.Partial = partial
			known := map[string]userLocation{}
			for _, ref := range refs {
				post, ok := found[ref.QuotePostID]
				if !ok || !quotes(post, request.PostID) {
					continue
				}
				response.Posts = append(response.Posts, post)
				if tenant, ok := s.Shards.Tenant(ref.QuoterCountryShardID); ok {
					known[string(ref.QuoterHandle)] = userLocation{
						did: ref.QuoterHubUserDID, tenant: tenant,
					}
				}
			}
			if err := attachEmbeds(
				ctx, s, identity.UserDID, response.Posts, known); err != nil {
				s.InternalError(ctx, w, "attach embeds", err)
				return
			}
		}
		if next != nil {
			signed, err := signKey(s, quotesPurpose, scope, *next)
			if err != nil {
				s.InternalError(ctx, w, "sign quote key", err)
				return
			}
			response.NextPaginationKey = &signed
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(ctx, w, http.StatusOK, response)
	}
}

// quotes reports whether post is a quote of the timeline post id. The
// quoter's tenant holds the words, so the owner's index alone is not proof.
func quotes(post postsspec.Post, id postsspec.PostID) bool {
	target := post.QuoteTarget
	return post.Kind == postsspec.KindQuote && target != nil &&
		target.Type == postsspec.QuoteTargetTimelinePost && target.PostID == id
}
