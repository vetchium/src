package articles

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	hubspec "github.com/vetchium/src/typespec/hub"
	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/handlers/hub/posts"
	"backend/internal/apiserver"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
	"backend/internal/postread"
)

// Get reads a published Article at its author's address and slug
// (ART-RD-005). The author's tenant holds the text.
func Get(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.GetArticleRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		author, details := posts.Locate(
			ctx, s, request.Owner,
			hubproblem.HubPostNotFoundError, hubproblem.HubPostUnavailableError,
		)
		if details != nil {
			s.Problem(ctx, w, details)
			return
		}
		var article articlesspec.Article
		var err error
		if author.Local {
			article, details, err = readLocal(
				ctx, s, identity.UserDID, author, request.Slug)
		} else {
			article, details, err = readRemote(
				ctx, s, identity.UserDID, author, request.Slug)
		}
		if err != nil {
			s.InternalError(ctx, w, "get article", err)
			return
		}
		if details != nil {
			s.Problem(ctx, w, details)
			return
		}
		page := []postsspec.Post{article.Post}
		if err := posts.MarkViewerState(
			ctx, s, identity.UserDID, page); err != nil {
			s.InternalError(ctx, w, "read viewer state", err)
			return
		}
		article.Post = page[0]
		writeJSON(s, w, r, article)
	}
}

func readLocal(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	author posts.Location,
	slug string,
) (articlesspec.Article, problem.Body, error) {
	found, err := postread.Reader{
		Queries: s.Queries, Pictures: s.PictureURLs, Images: s.ArticleImages,
	}.Article(ctx, viewer, author.DID, slug)
	if errors.Is(err, postread.ErrPostNotFound) {
		return articlesspec.Article{}, hubproblem.HubPostNotFoundError, nil
	}
	if err != nil {
		return articlesspec.Article{}, nil, err
	}
	return articlesspec.Article{
		Post: found.Post, Body: found.Body, Images: found.Images,
	}, nil, nil
}

// readRemote keeps no copy of what it reads (ART-RD-001).
func readRemote(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	author posts.Location, slug string,
) (articlesspec.Article, problem.Body, error) {
	handle, err := s.Queries.GetHubProfileViewer(ctx, viewer)
	if err != nil {
		return articlesspec.Article{}, nil, err
	}
	outcome, err := s.Posts.GetArticle(ctx, articlesspec.MeshGetArticleRequest{
		OwnerHubUserDID:  hubspec.HubUserDID(dbvalue.FormatUUID(author.DID)),
		ViewerHubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(viewer)),
		ViewerHandle:     hubspec.HubHandle(handle),
		Slug:             slug,
	})
	switch {
	case err != nil:
		return articlesspec.Article{}, hubproblem.HubPostUnavailableError, nil
	case outcome.Problem != nil &&
		outcome.Problem.Type == hubproblem.HubPostNotFoundError.Type:
		return articlesspec.Article{}, hubproblem.HubPostNotFoundError, nil
	case outcome.Problem != nil:
		return articlesspec.Article{}, hubproblem.HubPostUnavailableError, nil
	}
	return articlesspec.Article{
		Post: outcome.Value.Post.Post, Body: outcome.Value.Body,
		Images: outcome.Value.Images,
	}, nil, nil
}
