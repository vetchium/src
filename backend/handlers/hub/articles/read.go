package articles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/articles"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
	"backend/internal/postread"
)

const listMinePurpose = "hub:articles:list-mine"

// mineCursor is the position after the last Article of a page. The signature
// binds it to one author and one state filter.
type mineCursor struct {
	Author    string    `json:"author"`
	State     string    `json:"state"`
	UpdatedAt time.Time `json:"updated_at"`
	ArticleID string    `json:"article_id"`
}

func signMineKey(
	s *hubruntime.Server, cursor mineCursor,
) (common.PaginationKey, error) {
	payload, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return common.PaginationKey(credentials.SignValue(
		s.CredentialSubkey("pagination"), listMinePurpose, payload)), nil
}

func verifyMineKey(
	s *hubruntime.Server, author, state string, key common.PaginationKey,
) (mineCursor, bool) {
	payload, valid := credentials.VerifySignedValue(
		s.CredentialSubkey("pagination"), listMinePurpose, string(key))
	var cursor mineCursor
	if !valid || json.Unmarshal(payload, &cursor) != nil ||
		cursor.Author != author || cursor.State != state {
		return mineCursor{}, false
	}
	return cursor, true
}

// ListMine lists the caller's Articles without their texts, newest change
// first (ART-RD-007). Every plan may.
func ListMine(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.ListMyArticlesRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		author := dbvalue.FormatUUID(identity.UserDID)
		state := ""
		params := sqlc.ListMyHubArticlesParams{
			AuthorHubUserDid: identity.UserDID,
			PageLimit:        request.EffectiveLimit() + 1,
		}
		if request.State != nil {
			state = string(*request.State)
			params.State = sqlc.NullVetchiumHubArticleState{
				VetchiumHubArticleState: sqlc.VetchiumHubArticleState(state),
				Valid:                   true,
			}
		}
		if request.PaginationKey != nil {
			cursor, ok := verifyMineKey(s, author, state, *request.PaginationKey)
			if !ok {
				s.Problem(ctx, w, problem.InvalidPaginationKeyError)
				return
			}
			params.BeforeUpdatedAt = dbvalue.Timestamp(cursor.UpdatedAt)
			params.BeforeArticleID = dbvalue.Text(cursor.ArticleID)
		}
		rows, err := s.Queries.ListMyHubArticles(ctx, params)
		if err != nil {
			s.InternalError(ctx, w, "list articles", err)
			return
		}
		response := articlesspec.ListMyArticlesResponse{
			Articles: []articlesspec.MyArticleSummary{},
		}
		limit := int(request.EffectiveLimit())
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			key, err := signMineKey(s, mineCursor{
				Author: author, State: state,
				UpdatedAt: last.UpdatedAt.Time.UTC(), ArticleID: last.ArticleID,
			})
			if err != nil {
				s.InternalError(ctx, w, "sign pagination key", err)
				return
			}
			response.NextPaginationKey = &key
		}
		ids := make([]string, len(rows))
		for index, row := range rows {
			ids[index] = row.ArticleID
		}
		labels, err := postread.Labels(ctx, s.Queries, identity.UserDID, ids,
			common.ModerationTargetArticle)
		if err != nil {
			s.InternalError(ctx, w, "label hidden articles", err)
			return
		}
		for _, row := range rows {
			response.Articles = append(response.Articles,
				articlesspec.MyArticleSummary{
					ArticleStatus: statusRow{
						row.ArticleID, row.State, row.Slug, row.Revision,
						row.SavedRevision, row.LatestVersion, row.UpdatedAt,
						row.FirstPublishedAt,
					}.status(),
					Title:      row.Title,
					Moderation: labels[row.ArticleID],
				})
		}
		writeJSON(s, w, r, response)
	}
}

// CountMine counts the caller's Articles for each state. It takes no body.
func CountMine(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		counts, err := s.Queries.CountMyHubArticles(ctx, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "count articles", err)
			return
		}
		writeJSON(s, w, r, articlesspec.ArticleCounts{
			Draft: counts.Draft, Published: counts.Published,
			Unpublished: counts.Unpublished, Limit: articlesspec.MaxArticles,
		})
	}
}

// myArticle reads the working copy with its images (ART-RD-009). It returns
// pgx.ErrNoRows for an Article that is not the author's.
func myArticle(
	ctx context.Context, s *hubruntime.Server, q sqlc.Querier,
	author pgtype.UUID, id articlesspec.ArticleID,
) (articlesspec.MyArticle, error) {
	row, err := q.GetMyHubArticle(ctx, sqlc.GetMyHubArticleParams{
		ArticleID: string(id), AuthorHubUserDid: author,
	})
	if err != nil {
		return articlesspec.MyArticle{}, fmt.Errorf("read article: %w", err)
	}
	images, err := articles.Images(ctx, q, s.ArticleImages, author, row.Body)
	if err != nil {
		return articlesspec.MyArticle{}, err
	}
	labels, err := postread.Labels(ctx, q, author, []string{row.ArticleID},
		common.ModerationTargetArticle)
	if err != nil {
		return articlesspec.MyArticle{}, err
	}
	return articlesspec.MyArticle{
		ArticleStatus: statusRow{
			row.ArticleID, row.State, row.Slug, row.Revision,
			row.SavedRevision, row.LatestVersion, row.UpdatedAt,
			row.FirstPublishedAt,
		}.status(),
		Title: row.Title, Body: row.Body, Tags: tagsOf(row.TagOids),
		Images:     images,
		Moderation: labels[row.ArticleID],
	}, nil
}

// GetMine reads the caller's working copy. Every plan may.
func GetMine(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.GetMyArticleRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		article, err := myArticle(
			ctx, s, s.Queries, identity.UserDID, request.ArticleID)
		if errors.Is(err, pgx.ErrNoRows) {
			s.Problem(ctx, w, hubproblem.HubArticleNotFoundError)
			return
		}
		if err != nil {
			s.InternalError(ctx, w, "get article", err)
			return
		}
		writeJSON(s, w, r, article)
	}
}
