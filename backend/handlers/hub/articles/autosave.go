package articles

import (
	"fmt"
	"net/http"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/articles"
	"backend/internal/db/sqlc"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
	"backend/internal/postwrite"
)

// Autosave replaces the working copy and makes no version (ART-VER-001).
func Autosave(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.AutosaveArticleRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		var status articlesspec.ArticleStatus
		ok := onArticle(
			s, w, r, identity.CountryShardID, identity.UserDID,
			request.ArticleID, "autosave article",
			func(q *sqlc.Queries, l locked) (problem.Body, error) {
				switch {
				case !l.content.PlanEntitled:
					return planRequired(), nil
				case l.article.Revision != request.Revision:
					return hubproblem.HubArticleConflictError, nil
				}
				refusal, err := postwrite.UnknownTags(ctx, q, request.Tags)
				if refusal != nil || err != nil {
					return refusal, err
				}
				if _, err := q.UpdateHubArticleWorkingCopy(
					ctx, sqlc.UpdateHubArticleWorkingCopyParams{
						Title: request.Title, TagOids: postwrite.TagOIDs(request.Tags),
						ArticleID:        string(request.ArticleID),
						AuthorHubUserDid: identity.UserDID,
						Revision:         request.Revision,
						EntitledPlanOids: entitledPlans(), Body: request.Body,
						TenantID: s.TenantID,
					}); err != nil {
					return nil, fmt.Errorf("update working copy: %w", err)
				}
				if err := articles.ReplaceImageRefs(
					ctx, q, identity.UserDID, string(request.ArticleID),
					request.Body, l.content.LatestBody); err != nil {
					return nil, err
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
