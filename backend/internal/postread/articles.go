package postread

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	postsspec "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/articles"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

// authored is a post of a page and its author.
type authored struct {
	author pgtype.UUID
	post   *postsspec.Post
}

// attachArticles sets the card of each Article post of a page with one card
// read and one image read, however long the page is (ART-RD-002). It returns
// the IDs of the Article posts that have no card, which the caller leaves out.
func (r Reader) attachArticles(
	ctx context.Context, page []authored,
) (map[postsspec.PostID]bool, error) {
	ids := []string{}
	for _, item := range page {
		if item.post.Kind == postsspec.KindArticle {
			ids = append(ids, string(item.post.PostID))
		}
	}
	missing := map[postsspec.PostID]bool{}
	if len(ids) == 0 {
		return missing, nil
	}
	rows, err := r.Queries.GetHubArticleCards(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read article cards: %w", err)
	}
	cards := make(map[string]sqlc.GetHubArticleCardsRow, len(rows))
	named := map[string][]pgtype.UUID{}
	wanted := []pgtype.UUID{}
	for _, row := range rows {
		cards[row.ArticleID] = row
		for _, name := range articlesspec.ArticleImageIDs(row.Excerpt) {
			id, err := dbvalue.ParseUUID(name)
			if err != nil {
				return nil, fmt.Errorf("parse article image ID: %w", err)
			}
			named[row.ArticleID] = append(named[row.ArticleID], id)
			wanted = append(wanted, id)
		}
	}
	images := map[pgtype.UUID]sqlc.ListHubArticleCardImagesRow{}
	if len(wanted) > 0 {
		found, err := r.Queries.ListHubArticleCardImages(ctx, wanted)
		if err != nil {
			return nil, fmt.Errorf("list article card images: %w", err)
		}
		for _, image := range found {
			images[image.ObjectID] = image
		}
	}
	for _, item := range page {
		if item.post.Kind != postsspec.KindArticle {
			continue
		}
		row, ok := cards[string(item.post.PostID)]
		if !ok {
			missing[item.post.PostID] = true
			continue
		}
		card := &postsspec.ArticleCard{
			Slug: row.Slug.String, Title: row.Title, Excerpt: row.Excerpt,
			ExcerptTruncated: row.ExcerptTruncated,
			Images:           []postsspec.ArticleImage{},
			ReadingMinutes:   row.ReadingMinutes,
			UpdatedAt:        row.UpdatedAt.Time.UTC(),
		}
		for _, id := range named[row.ArticleID] {
			image, ok := images[id]
			// An Article shows only its author's images.
			if !ok || image.HubUserDid != item.author {
				continue
			}
			signed, err := articles.Signed(
				ctx, r.Images, id, image.Width, image.Height)
			if err != nil {
				return nil, err
			}
			card.Images = append(card.Images, signed)
		}
		item.post.Article = card
	}
	return missing, nil
}

// Article is a published Article with its full text (ART-RD-005).
type Article struct {
	Post   postsspec.Post
	Body   string
	Images []articlesspec.ArticleImage
}

// Article reads the published Article of an author this tenant homes at slug,
// a hidden one only for its author. It returns ErrPostNotFound for any other.
func (r Reader) Article(
	ctx context.Context, viewer, author pgtype.UUID, slug string,
) (Article, error) {
	row, err := r.Queries.GetHubPublishedArticleBySlug(
		ctx, sqlc.GetHubPublishedArticleBySlugParams{
			AuthorHubUserDid: author, Slug: slug,
		})
	if errors.Is(err, pgx.ErrNoRows) {
		return Article{}, ErrPostNotFound
	}
	if err != nil {
		return Article{}, fmt.Errorf("read article: %w", err)
	}
	// Get leaves out a hidden post unless viewer is the author, and the text
	// goes out only with its post.
	posts, err := r.Get(ctx, viewer, author,
		[]postsspec.PostID{postsspec.PostID(row.ArticleID)})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && len(posts) == 0) {
		return Article{}, ErrPostNotFound
	}
	if err != nil {
		return Article{}, err
	}
	images, err := articles.Images(ctx, r.Queries, r.Images, author, row.Body)
	if err != nil {
		return Article{}, err
	}
	return Article{Post: posts[0], Body: row.Body, Images: images}, nil
}
