package articles

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/articles"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
)

const saveVersionOperation = "hub:articles:save-version"

// SaveVersion copies the working copy into a new version, which readers of a
// published Article see at once (ART-VER-002, ART-VER-003). A repeat of the
// Idempotency-Key makes no second version.
func SaveVersion(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.SaveArticleVersionRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		w.Header().Set("Cache-Control", "no-store")
		handlerauth.RunIdempotent(
			s, w, r, identity.CountryShardID, saveVersionOperation,
			dbvalue.FormatUUID(identity.UserDID), key, request,
			s.CurrentTime().Add(replayWindow),
			func(q *sqlc.Queries) (
				handlerauth.Result[articlesspec.ArticleStatus],
				*handlerauth.Problem, error,
			) {
				var none handlerauth.Result[articlesspec.ArticleStatus]
				l, refusal, err := lockArticle(
					ctx, q, identity.UserDID, request.ArticleID)
				if err != nil {
					return none, nil, err
				}
				switch {
				case refusal != nil:
				case !l.content.PlanEntitled:
					refusal = planRequired()
				case l.article.Revision != request.Revision:
					refusal = hubproblem.HubArticleConflictError
				case l.article.State == sqlc.VetchiumHubArticleStatePublished:
					// A published Article has a slug already.
					missing := missingFields(l)
					if len(missing) != 0 {
						refusal = hubproblem.HubArticleIncompleteError(missing)
					}
				}
				if refusal != nil {
					return handlerauth.Failure[articlesspec.ArticleStatus](refusal)
				}
				if err := articles.MakeVersion(ctx, q, articles.Version{
					Article: l.article, Author: identity.UserDID,
					Body: l.content.Body, EntitledPlans: entitledPlans(),
					TenantID:       s.TenantID,
					IdempotencyKey: dbvalue.Text(string(key)),
				}); err != nil {
					return none, nil, err
				}
				status, err := writtenStatus(
					ctx, q, identity.UserDID, request.ArticleID)
				if err != nil {
					return none, nil, err
				}
				return handlerauth.Result[articlesspec.ArticleStatus]{
					Status: http.StatusOK, Body: status,
				}, nil, nil
			})
	}
}

// ListVersions lists the kept versions without their texts (ART-RD-008).
func ListVersions(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.ListArticleVersionsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		rows, err := s.Queries.ListHubArticleVersions(
			ctx, sqlc.ListHubArticleVersionsParams{
				ArticleID:        string(request.ArticleID),
				AuthorHubUserDid: identity.UserDID,
			})
		if err != nil {
			s.InternalError(ctx, w, "list article versions", err)
			return
		}
		// An empty list can also mean that the Article is not the caller's.
		if len(rows) == 0 {
			_, err := s.Queries.GetMyHubArticle(ctx, sqlc.GetMyHubArticleParams{
				ArticleID:        string(request.ArticleID),
				AuthorHubUserDid: identity.UserDID,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				s.Problem(ctx, w, hubproblem.HubArticleNotFoundError)
				return
			}
			if err != nil {
				s.InternalError(ctx, w, "read article", err)
				return
			}
		}
		response := articlesspec.ListArticleVersionsResponse{
			Versions: []articlesspec.ArticleVersionSummary{},
		}
		for _, row := range rows {
			response.Versions = append(response.Versions,
				articlesspec.ArticleVersionSummary{
					Version: row.Version, Title: row.Title,
					CreatedAt: row.CreatedAt.Time.UTC(),
				})
		}
		writeJSON(s, w, r, response)
	}
}

// GetVersion reads one kept version with its text.
func GetVersion(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.GetArticleVersionRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		row, err := s.Queries.GetHubArticleVersion(
			ctx, sqlc.GetHubArticleVersionParams{
				ArticleID: string(request.ArticleID), Version: request.Version,
				AuthorHubUserDid: identity.UserDID,
			})
		if errors.Is(err, pgx.ErrNoRows) {
			s.Problem(ctx, w, hubproblem.HubArticleNotFoundError)
			return
		}
		if err != nil {
			s.InternalError(ctx, w, "read article version", err)
			return
		}
		images, err := articles.Images(ctx, s.Queries, s.ArticleImages,
			identity.UserDID, row.Body)
		if err != nil {
			s.InternalError(ctx, w, "read article images", err)
			return
		}
		writeJSON(s, w, r, articlesspec.ArticleVersion{
			ArticleVersionSummary: articlesspec.ArticleVersionSummary{
				Version: row.Version, Title: row.Title,
				CreatedAt: row.CreatedAt.Time.UTC(),
			},
			Body: row.Body, Tags: tagsOf(row.TagOids), Images: images,
		})
	}
}
