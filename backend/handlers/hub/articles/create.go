package articles

import (
	"errors"
	"net/http"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/middleware"
	"backend/internal/postid"
)

const createOperation = "hub:articles:create"

// Create makes a draft with an empty text.
func Create(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.CreateArticleRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		title := ""
		if request.Title != nil {
			title = *request.Title
		}
		w.Header().Set("Cache-Control", "no-store")
		handlerauth.RunIdempotent(
			s, w, r, identity.CountryShardID, createOperation,
			dbvalue.FormatUUID(identity.UserDID), key, request,
			s.CurrentTime().Add(replayWindow),
			func(q *sqlc.Queries) (
				handlerauth.Result[articlesspec.MyArticle],
				*handlerauth.Problem, error,
			) {
				var none handlerauth.Result[articlesspec.MyArticle]
				id, err := postid.New()
				if err != nil {
					return none, nil, err
				}
				inserted, err := q.InsertHubArticle(ctx, sqlc.InsertHubArticleParams{
					CapLimit:         articlesspec.MaxArticles,
					AuthorHubUserDid: identity.UserDID, ArticleID: id,
					Title: title, EntitledPlanOids: entitledPlans(),
					TenantID:       s.TenantID,
					IdempotencyKey: dbvalue.Text(string(key)),
				})
				if err != nil {
					return none, nil, err
				}
				switch {
				case inserted.InsertedRows > 0:
				case !inserted.UserActive:
					return handlerauth.AuthenticationFailure[articlesspec.MyArticle](
						hubproblem.AuthenticationRequiredError,
						hubauthn.BearerChallenge)
				case !inserted.PlanEntitled:
					return handlerauth.Failure[articlesspec.MyArticle](planRequired())
				case inserted.LimitReached:
					return handlerauth.Failure[articlesspec.MyArticle](
						hubproblem.HubArticleLimitReachedError)
				default:
					return none, nil, errors.New("article was not created")
				}
				article, err := myArticle(ctx, s, q, identity.UserDID,
					articlesspec.ArticleID(id))
				if err != nil {
					return none, nil, err
				}
				return handlerauth.Result[articlesspec.MyArticle]{
					Status: http.StatusCreated, Body: article,
				}, nil, nil
			})
	}
}
