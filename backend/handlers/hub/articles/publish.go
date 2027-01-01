package articles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/articles"
	"backend/internal/db/sqlc"
	hubruntime "backend/internal/hub"
	"backend/internal/hubfollows"
	"backend/internal/middleware"
	"backend/internal/postwrite"
)

// missingFields names what keeps the working copy from being shown to readers
// (ART-PUB-001).
func missingFields(l locked) []hubproblem.HubArticleRequiredField {
	missing := []hubproblem.HubArticleRequiredField{}
	if !l.article.Slug.Valid {
		missing = append(missing, hubproblem.HubArticleSlugField)
	}
	if l.article.Title == "" {
		missing = append(missing, hubproblem.HubArticleTitleField)
	}
	if strings.TrimSpace(l.content.Body) == "" {
		missing = append(missing, hubproblem.HubArticleBodyField)
	}
	return missing
}

// Publish shows the working copy to readers (ART-PUB-001 to ART-PUB-004).
func Publish(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.PublishArticleRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		handle, err := s.Queries.GetHubProfileViewer(ctx, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "read author", err)
			return
		}
		author := hubfollows.User{
			DID: identity.UserDID, Handle: handle,
			CountryShardID: identity.CountryShardID,
		}
		var status articlesspec.ArticleStatus
		ok := onArticle(
			s, w, r, identity.CountryShardID, identity.UserDID,
			request.ArticleID, "publish article",
			func(q *sqlc.Queries, l locked) (problem.Body, error) {
				switch {
				case !l.content.PlanEntitled:
					return planRequired(), nil
				case l.article.Revision != request.Revision:
					return hubproblem.HubArticleConflictError, nil
				}
				if missing := missingFields(l); len(missing) != 0 {
					return hubproblem.HubArticleIncompleteError(missing), nil
				}
				refusal, err := publish(
					ctx, s, q, l, author, request.AllowReplies)
				if refusal != nil || err != nil {
					return refusal, err
				}
				status, err = writtenStatus(
					ctx, q, identity.UserDID, request.ArticleID)
				return nil, err
			})
		if ok {
			writeJSON(s, w, r, status)
		}
	}
}

// publish writes nothing for a published Article whose working copy is its
// newest version (ART-PUB-002).
func publish(
	ctx context.Context, s *hubruntime.Server, q *sqlc.Queries, l locked,
	author hubfollows.User, allowReplies *bool,
) (problem.Body, error) {
	article := l.article
	if article.LatestVersion == 0 || article.Revision != article.SavedRevision {
		if err := articles.MakeVersion(ctx, q, articles.Version{
			Article: article, Author: author.DID, Body: l.content.Body,
			EntitledPlans: entitledPlans(), TenantID: s.TenantID,
		}); err != nil {
			return nil, err
		}
	}
	// Readers see a published Article already.
	if article.State == sqlc.VetchiumHubArticleStatePublished {
		return nil, nil
	}
	published, err := q.PublishHubArticle(ctx, sqlc.PublishHubArticleParams{
		ArticleID: article.ArticleID, AuthorHubUserDid: author.DID,
		EntitledPlanOids: entitledPlans(), TenantID: s.TenantID,
	})
	if err != nil {
		return nil, fmt.Errorf("publish article: %w", err)
	}
	if article.State == sqlc.VetchiumHubArticleStateUnpublished {
		var allow pgtype.Bool
		if allowReplies != nil {
			allow = pgtype.Bool{Bool: *allowReplies, Valid: true}
		}
		if _, err := q.SetHubArticlePostLive(
			ctx, sqlc.SetHubArticlePostLiveParams{
				AllowReplies: allow, PostID: article.ArticleID,
				AuthorHubUserDid: author.DID,
			}); err != nil {
			return nil, fmt.Errorf("show article post: %w", err)
		}
		return nil, nil
	}
	since, capLimit := postwrite.Cap(s.CurrentTime())
	inserted, err := q.InsertHubArticlePost(ctx, sqlc.InsertHubArticlePostParams{
		CapLimit: capLimit, AuthorHubUserDid: author.DID, Since: since,
		PostID:       article.ArticleID,
		AllowReplies: allowReplies == nil || *allowReplies,
		TagOids:      article.TagOids, EntitledPlanOids: entitledPlans(),
	})
	if err != nil {
		return nil, fmt.Errorf("insert article post: %w", err)
	}
	if inserted.InsertedRows == 0 {
		if inserted.CapReached {
			return hubproblem.HubPostLimitReachedError, nil
		}
		return nil, errors.New("article post was not inserted")
	}
	// The post's created_at is this transaction's time, as the first publish.
	return nil, postwrite.AddOwnEntry(ctx, q, author, article.ArticleID,
		published.FirstPublishedAt.Time.UTC())
}

// Unpublish hides an Article and keeps its replies, quotes, Repeats, and
// counts (ART-PUB-005). Every plan may.
func Unpublish(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.UnpublishArticleRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		ok := onArticle(
			s, w, r, identity.CountryShardID, identity.UserDID,
			request.ArticleID, "unpublish article",
			func(q *sqlc.Queries, l locked) (problem.Body, error) {
				if l.article.State != sqlc.VetchiumHubArticleStatePublished {
					return hubproblem.HubArticleNotFoundError, nil
				}
				if _, err := q.UnpublishHubArticle(
					ctx, sqlc.UnpublishHubArticleParams{
						ArticleID:        l.article.ArticleID,
						AuthorHubUserDid: identity.UserDID, TenantID: s.TenantID,
					}); err != nil {
					return nil, fmt.Errorf("unpublish article: %w", err)
				}
				if _, err := q.SetHubArticlePostUnpublished(
					ctx, sqlc.SetHubArticlePostUnpublishedParams{
						PostID:           l.article.ArticleID,
						AuthorHubUserDid: identity.UserDID,
					}); err != nil {
					return nil, fmt.Errorf("hide article post: %w", err)
				}
				return nil, nil
			})
		if ok {
			w.Header().Set("Cache-Control", "no-store")
			s.Empty(ctx, w, http.StatusNoContent)
		}
	}
}
