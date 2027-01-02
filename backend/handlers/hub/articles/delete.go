package articles

import (
	"fmt"
	"net/http"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/apiserver"
	"backend/internal/articles"
	"backend/internal/db/sqlc"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
)

// Delete removes an Article in every state for good (ART-PUB-008). Every plan
// may.
func Delete(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.DeleteArticleRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		ok := onLocked(
			s, w, r, identity.CountryShardID, identity.UserDID,
			request.ArticleID, "delete article",
			lockAnyArticle,
			func(q *sqlc.Queries, l locked) (problem.Body, error) {
				// The references end first, so that their images are marked
				// unused.
				if err := articles.ReplaceImageRefs(
					ctx, q, identity.UserDID, l.article.ArticleID); err != nil {
					return nil, err
				}
				if _, err := q.DeleteHubArticle(ctx, sqlc.DeleteHubArticleParams{
					ArticleID:        l.article.ArticleID,
					AuthorHubUserDid: identity.UserDID, TenantID: s.TenantID,
				}); err != nil {
					return nil, fmt.Errorf("delete article: %w", err)
				}
				// A draft has no post. Post cleanup takes a removed one.
				if _, err := q.RemoveHubArticlePost(
					ctx, sqlc.RemoveHubArticlePostParams{
						PostID:           l.article.ArticleID,
						AuthorHubUserDid: identity.UserDID,
					}); err != nil {
					return nil, fmt.Errorf("remove article post: %w", err)
				}
				return nil, nil
			})
		if ok {
			w.Header().Set("Cache-Control", "no-store")
			s.Empty(ctx, w, http.StatusNoContent)
		}
	}
}
