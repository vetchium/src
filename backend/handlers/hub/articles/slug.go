package articles

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5/pgconn"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
)

// slugIndex makes a slug unique for its author over all states (ART-SLG-002).
const slugIndex = "hub_articles_author_slug_idx"

func slugTaken(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" &&
		pgErr.ConstraintName == slugIndex
}

// SetSlug changes the slug at once, in every state. Nothing redirects from the
// old one (ART-SLG-003).
func SetSlug(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.SetArticleSlugRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		var status articlesspec.ArticleStatus
		ok := onArticle(
			s, w, r, identity.CountryShardID, identity.UserDID,
			request.ArticleID, "set article slug",
			func(q *sqlc.Queries, l locked) (problem.Body, error) {
				if !l.content.PlanEntitled {
					return planRequired(), nil
				}
				_, err := q.SetHubArticleSlug(ctx, sqlc.SetHubArticleSlugParams{
					Slug: request.Slug, ArticleID: string(request.ArticleID),
					AuthorHubUserDid: identity.UserDID,
					EntitledPlanOids: entitledPlans(), TenantID: s.TenantID,
				})
				if slugTaken(err) {
					return hubproblem.HubArticleSlugTakenError, nil
				}
				if err != nil {
					return nil, fmt.Errorf("set article slug: %w", err)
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
