package articles

import (
	"context"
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

	"backend/internal/db/sqlc"
	hubruntime "backend/internal/hub"
	"backend/internal/shardtx"
)

// replayWindow is how long a create or a Save version answers a repeat of its
// key with the first answer (ART-VER-002).
const replayWindow = 24 * time.Hour

// locked is one Article that this transaction holds locked, and what the
// refusals and the writes read besides its row.
type locked struct {
	article sqlc.LockHubArticleRow
	content sqlc.GetHubArticleContentRow
}

// lockArticle is lockAnyArticle for a write, which an Article an administrator
// hid refuses (MOD-PST-007). Only its removal goes on.
func lockArticle(
	ctx context.Context, q *sqlc.Queries, author pgtype.UUID,
	id articlesspec.ArticleID,
) (locked, problem.Body, error) {
	l, refusal, err := lockAnyArticle(ctx, q, author, id)
	if err == nil && refusal == nil && l.content.PostHidden {
		return l, hubproblem.ContentHiddenError, nil
	}
	return l, refusal, err
}

// lockAnyArticle locks the author's Article before anything else reads it, so
// that a write which waited sees what the other one committed (ART-VER-006).
// Another user's Article is refused as a missing one.
func lockAnyArticle(
	ctx context.Context, q *sqlc.Queries, author pgtype.UUID,
	id articlesspec.ArticleID,
) (locked, problem.Body, error) {
	article, err := q.LockHubArticle(ctx, sqlc.LockHubArticleParams{
		ArticleID: string(id), AuthorHubUserDid: author,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return locked{}, hubproblem.HubArticleNotFoundError, nil
	}
	if err != nil {
		return locked{}, nil, fmt.Errorf("lock article: %w", err)
	}
	content, err := q.GetHubArticleContent(ctx, sqlc.GetHubArticleContentParams{
		EntitledPlanOids: entitledPlans(), ArticleID: string(id),
		AuthorHubUserDid: author,
	})
	if err != nil {
		return locked{}, nil, fmt.Errorf("read article content: %w", err)
	}
	return locked{article: article, content: content}, nil, nil
}

// onArticle is onLocked for a write that a hidden Article refuses.
func onArticle(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	countryShardID int32, author pgtype.UUID, id articlesspec.ArticleID,
	operation string,
	work func(*sqlc.Queries, locked) (problem.Body, error),
) bool {
	return onLocked(s, w, r, countryShardID, author, id, operation,
		lockArticle, work)
}

// onLocked runs work on the Article that lock locks in one transaction, which
// commits unless work refuses. It writes the problem itself and reports whether
// the caller should answer success.
func onLocked(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	countryShardID int32, author pgtype.UUID, id articlesspec.ArticleID,
	operation string,
	lock func(
		context.Context, *sqlc.Queries, pgtype.UUID, articlesspec.ArticleID,
	) (locked, problem.Body, error),
	work func(*sqlc.Queries, locked) (problem.Body, error),
) bool {
	ctx := r.Context()
	refusal, err := func() (problem.Body, error) {
		tx, err := shardtx.Begin(ctx, s.DB, countryShardID)
		if err != nil {
			return nil, err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		q := sqlc.New(tx)
		article, refusal, err := lock(ctx, q, author, id)
		if refusal != nil || err != nil {
			return refusal, err
		}
		refusal, err = work(q, article)
		if refusal != nil || err != nil {
			return refusal, err
		}
		return nil, tx.Commit(ctx)
	}()
	if err != nil {
		s.InternalError(ctx, w, operation, err)
		return false
	}
	if refusal != nil {
		s.Problem(ctx, w, refusal)
		return false
	}
	return true
}

// statusRow is what every read of an Article's state holds.
type statusRow struct {
	id                                     string
	state                                  sqlc.VetchiumHubArticleState
	slug                                   pgtype.Text
	revision, savedRevision, latestVersion int32
	updatedAt, firstPublishedAt            pgtype.Timestamptz
}

func (r statusRow) status() articlesspec.ArticleStatus {
	status := articlesspec.ArticleStatus{
		ArticleID:         articlesspec.ArticleID(r.id),
		State:             articlesspec.ArticleState(r.state),
		Revision:          r.revision,
		LatestVersion:     r.latestVersion,
		HasUnsavedChanges: r.revision != r.savedRevision,
		UpdatedAt:         r.updatedAt.Time.UTC(),
	}
	if r.slug.Valid {
		slug := r.slug.String
		status.Slug = &slug
	}
	if r.firstPublishedAt.Valid {
		at := r.firstPublishedAt.Time.UTC()
		status.FirstPublishedAt = &at
	}
	return status
}

// writtenStatus reads the Article again after a write, in its transaction.
func writtenStatus(
	ctx context.Context, q *sqlc.Queries, author pgtype.UUID,
	id articlesspec.ArticleID,
) (articlesspec.ArticleStatus, error) {
	row, err := q.LockHubArticle(ctx, sqlc.LockHubArticleParams{
		ArticleID: string(id), AuthorHubUserDid: author,
	})
	if err != nil {
		return articlesspec.ArticleStatus{}, fmt.Errorf(
			"read written article: %w", err)
	}
	return statusRow{
		row.ArticleID, row.State, row.Slug, row.Revision, row.SavedRevision,
		row.LatestVersion, row.UpdatedAt, row.FirstPublishedAt,
	}.status(), nil
}

// tagsOf returns the stored tags, nil when none.
func tagsOf(oids []string) []common.OpeningTagOID {
	if len(oids) == 0 {
		return nil
	}
	tags := make([]common.OpeningTagOID, len(oids))
	for index, oid := range oids {
		tags[index] = common.OpeningTagOID(oid)
	}
	return tags
}

func writeJSON(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request, body any,
) {
	w.Header().Set("Cache-Control", "no-store")
	s.JSON(r.Context(), w, http.StatusOK, body)
}
