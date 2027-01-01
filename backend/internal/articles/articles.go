// Package articles holds what the writes and reads of Hub Articles share
// (agent-guides/articles.md).
package articles

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"

	"backend/internal/articletext"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

// ImageSigner signs a read URL for an Article image of this tenant.
type ImageSigner interface {
	SignArticleImageGet(context.Context, pgtype.UUID) (string, error)
}

// imageIDs is the distinct images that texts name, in order of first use.
func imageIDs(texts ...string) ([]pgtype.UUID, error) {
	ids := []pgtype.UUID{}
	seen := map[string]bool{}
	for _, text := range texts {
		for _, name := range articlesspec.ArticleImageIDs(text) {
			if seen[name] {
				continue
			}
			seen[name] = true
			id, err := dbvalue.ParseUUID(name)
			if err != nil {
				return nil, fmt.Errorf("parse article image ID: %w", err)
			}
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// ReplaceImageRefs makes the Article's references the author's active images
// that texts name: the working text and the newest version's text, or nothing
// for a deletion (ART-IMG-002). The caller holds the Article's lock, which
// also shows that the Article is the author's.
func ReplaceImageRefs(
	ctx context.Context, q *sqlc.Queries, author pgtype.UUID, articleID string,
	texts ...string,
) error {
	ids, err := imageIDs(texts...)
	if err != nil {
		return err
	}
	if _, err := q.LockHubArticleImagesForRefs(
		ctx, sqlc.LockHubArticleImagesForRefsParams{
			AuthorHubUserDid: author, ObjectIds: ids, ArticleID: articleID,
		}); err != nil {
		return fmt.Errorf("lock article images: %w", err)
	}
	if _, err := q.ReplaceHubArticleImageRefs(
		ctx, sqlc.ReplaceHubArticleImageRefsParams{
			AuthorHubUserDid: author, ObjectIds: ids, ArticleID: articleID,
		}); err != nil {
		return fmt.Errorf("replace article image references: %w", err)
	}
	return nil
}

// Version is what MakeVersion copies: the Article as its lock read it and its
// working text.
type Version struct {
	Article        sqlc.LockHubArticleRow
	Author         pgtype.UUID
	Body           string
	EntitledPlans  []string
	TenantID       string
	IdempotencyKey pgtype.Text
}

// MakeVersion copies the locked working copy into the next version, keeps the
// newest MaxVersions, and, when readers see the Article, shows it to them at
// once (ART-VER-002 to ART-VER-004). The caller holds the Article's lock and
// checked the author's plan.
func MakeVersion(ctx context.Context, q *sqlc.Queries, v Version) error {
	excerpt, truncated := articletext.Excerpt(v.Body)
	if _, err := q.InsertHubArticleVersion(
		ctx, sqlc.InsertHubArticleVersionParams{
			ArticleID: v.Article.ArticleID, AuthorHubUserDid: v.Author,
			EntitledPlanOids: v.EntitledPlans, Excerpt: excerpt,
			ExcerptTruncated: truncated,
			ReadingMinutes:   articletext.ReadingMinutes(v.Body),
			TenantID:         v.TenantID, IdempotencyKey: v.IdempotencyKey,
		}); err != nil {
		return fmt.Errorf("insert article version: %w", err)
	}
	if _, err := q.PruneHubArticleVersions(
		ctx, sqlc.PruneHubArticleVersionsParams{
			ArticleID: v.Article.ArticleID, Keep: articlesspec.MaxVersions,
		}); err != nil {
		return fmt.Errorf("prune article versions: %w", err)
	}
	// The newest version is now the working text.
	if err := ReplaceImageRefs(
		ctx, q, v.Author, v.Article.ArticleID, v.Body); err != nil {
		return err
	}
	if v.Article.State != sqlc.VetchiumHubArticleStatePublished {
		return nil
	}
	if _, err := q.UpdateHubArticlePostForVersion(
		ctx, sqlc.UpdateHubArticlePostForVersionParams{
			TagOids: v.Article.TagOids, PostID: v.Article.ArticleID,
			AuthorHubUserDid: v.Author,
		}); err != nil {
		return fmt.Errorf("update article post: %w", err)
	}
	return nil
}

// Signed is one stored image with a URL that its reader can load (ART-IMG-007).
func Signed(
	ctx context.Context, signer ImageSigner, id pgtype.UUID,
	width, height int32,
) (articlesspec.ArticleImage, error) {
	if signer == nil {
		return articlesspec.ArticleImage{}, errors.New(
			"article image URL signer unavailable")
	}
	url, err := signer.SignArticleImageGet(ctx, id)
	if err != nil {
		return articlesspec.ArticleImage{}, fmt.Errorf(
			"sign article image: %w", err)
	}
	return articlesspec.ArticleImage{
		ImageID: dbvalue.FormatUUID(id), URL: url,
		Width: width, Height: height,
	}, nil
}

// Images are the author's stored images that body names, each with a signed
// URL. A deleted image is left out (ART-IMG-005, ART-IMG-007).
func Images(
	ctx context.Context, q sqlc.Querier, signer ImageSigner,
	author pgtype.UUID, body string,
) ([]articlesspec.ArticleImage, error) {
	ids, err := imageIDs(body)
	if err != nil {
		return nil, err
	}
	images := []articlesspec.ArticleImage{}
	if len(ids) == 0 {
		return images, nil
	}
	rows, err := q.ListActiveHubArticleImages(
		ctx, sqlc.ListActiveHubArticleImagesParams{
			HubUserDid: author, ObjectIds: ids,
		})
	if err != nil {
		return nil, fmt.Errorf("list article images: %w", err)
	}
	found := make(map[pgtype.UUID]sqlc.ListActiveHubArticleImagesRow, len(rows))
	for _, row := range rows {
		found[row.ObjectID] = row
	}
	for _, id := range ids {
		row, ok := found[id]
		if !ok {
			continue
		}
		image, err := Signed(ctx, signer, id, row.Width, row.Height)
		if err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, nil
}
