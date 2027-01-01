package main

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"net/http"
	"strings"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub/articles"
	"github.com/vetchium/src/typespec/hub/posts"
	hubprofile "github.com/vetchium/src/typespec/hub/profile"
)

// seedArticleText is the published Article. It holds each Markdown construct
// and names its two images by placeholder.
//
//go:embed hub_article.md
var seedArticleText string

const (
	seedArticleTitle = "Writing decisions down: what worked for our team"
	seedArticleSlug  = "writing-decisions-down"

	seedUnpublishedTitle = "Notes on hiring interns"
	seedUnpublishedSlug  = "notes-on-hiring-interns"
	seedUnpublishedBody  = "An earlier version of our intern programme. I am rewriting it."

	seedDraftTitle = "Running a useful retrospective"
	seedDraftBody  = "Start with what changed since the last one.\n\n- TODO: add examples"

	seedArticleReplyBody = "We started the same habit last quarter. The review date helps most."
	seedArticleQuoteBody = "A practical guide to decision records."
)

var seedArticleTags = []common.OpeningTagOID{"project-management"}

// seedArticleImages are the bar heights of the two charts of the published
// Article, in the order of its placeholders.
var seedArticleImages = []struct {
	placeholder string
	bars        []int
}{
	{"{{first-image}}", []int{90, 78, 61, 40, 27, 18}},
	{"{{second-image}}", []int{52, 70, 44, 31}},
}

// seedChart draws a bar chart, so that no image file is checked in. Each bar
// height is a percentage of the drawing area.
func seedChart(bars []int) ([]byte, error) {
	const width, height, margin, gap = 1200, 600, 60, 40
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	fill := func(area image.Rectangle, shade color.RGBA) {
		draw.Draw(canvas, area, image.NewUniform(shade), image.Point{}, draw.Src)
	}
	fill(canvas.Bounds(), color.RGBA{R: 244, G: 246, B: 250, A: 255})
	base := height - margin
	fill(image.Rect(margin, base, width-margin, base+4), color.RGBA{R: 60, G: 66, B: 82, A: 255})
	step := (width - 2*margin) / len(bars)
	for index, percent := range bars {
		left := margin + index*step + gap/2
		top := base - (base-margin)*percent/100
		fill(image.Rect(left, top, left+step-gap, base), color.RGBA{R: 47, G: 111, B: 196, A: 255})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// seedArticles gives the author one published Article, one unpublished
// Article, and one draft. A user of another region replies to the published
// one, and another quotes it. An author who has an Article is left alone.
func (s *postSeeder) seedArticles(
	ctx context.Context, author, replier, quoter postSeedUser,
) error {
	var existing articles.ListMyArticlesResponse
	if err := s.hubPost(ctx, author.seededApplicant, "articles/list-mine",
		articles.ListMyArticlesRequest{}, http.StatusOK, &existing); err != nil {
		return fmt.Errorf("list Articles of %s: %w", author.email, err)
	}
	if len(existing.Articles) > 0 {
		log.Printf("Articles of %s already seeded; skipping", s.tenant)
		return nil
	}

	body := seedArticleText
	for _, chart := range seedArticleImages {
		uploaded, err := s.uploadArticleImage(ctx, author, chart.bars)
		if err != nil {
			return fmt.Errorf("upload Article image of %s: %w", author.email, err)
		}
		body = strings.ReplaceAll(body, chart.placeholder, uploaded.ImageID)
	}
	published, err := s.publishArticle(ctx, author, seedArticleTitle, body, seedArticleSlug, seedArticleTags)
	if err != nil {
		return err
	}
	unpublished, err := s.publishArticle(ctx, author, seedUnpublishedTitle, seedUnpublishedBody, seedUnpublishedSlug, nil)
	if err != nil {
		return err
	}
	if err := s.hubPost(ctx, author.seededApplicant, "articles/unpublish",
		articles.UnpublishArticleRequest{ArticleID: unpublished}, http.StatusNoContent, nil); err != nil {
		return fmt.Errorf("unpublish Article of %s: %w", author.email, err)
	}
	if _, err := s.writeArticle(ctx, author, seedDraftTitle, seedDraftBody, nil); err != nil {
		return err
	}

	if _, err := s.reply(ctx, replier, author, posts.Post{PostID: published}, nil, seedArticleReplyBody); err != nil {
		return err
	}
	if err := s.hubPost(ctx, quoter.seededApplicant, "posts/create-quote", posts.CreateQuoteRequest{
		Target: posts.QuoteTarget{
			Type: posts.QuoteTargetTimelinePost, Owner: hubprofile.ProfileAddress(author.handle), PostID: published,
		},
		Body: seedArticleQuoteBody,
	}, http.StatusCreated, nil); err != nil {
		return fmt.Errorf("quote Article as %s: %w", quoter.email, err)
	}
	log.Printf("seeded Articles of %s by %s", s.tenant, author.email)
	return nil
}

func (s *postSeeder) uploadArticleImage(
	ctx context.Context, author postSeedUser, bars []int,
) (articles.ArticleImage, error) {
	chart, err := seedChart(bars)
	if err != nil {
		return articles.ArticleImage{}, err
	}
	session, err := s.hubLogin(ctx, author.seededApplicant)
	if err != nil {
		return articles.ArticleImage{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		session.origin+"/api/hub/articles/upload-image", bytes.NewReader(chart))
	if err != nil {
		return articles.ArticleImage{}, err
	}
	request.Header.Set("Content-Type", string(articles.ImagePNG))
	request.Header.Set("Idempotency-Key", newIdempotencyKey())
	request.Header.Set("Authorization", "Bearer "+session.token)
	var uploaded articles.ArticleImage
	err = s.do(request, http.StatusCreated, &uploaded)
	return uploaded, err
}

// writeArticle creates an Article and autosaves its working copy.
func (s *postSeeder) writeArticle(
	ctx context.Context, author postSeedUser, title, body string, tags []common.OpeningTagOID,
) (articles.ArticleStatus, error) {
	var created articles.MyArticle
	if err := s.hubPost(ctx, author.seededApplicant, "articles/create",
		articles.CreateArticleRequest{Title: &title}, http.StatusCreated, &created); err != nil {
		return articles.ArticleStatus{}, fmt.Errorf("create Article of %s: %w", author.email, err)
	}
	var saved articles.ArticleStatus
	if err := s.hubPost(ctx, author.seededApplicant, "articles/autosave", articles.AutosaveArticleRequest{
		ArticleID: created.ArticleID, Revision: created.Revision,
		Title: title, Body: body, Tags: tags,
	}, http.StatusOK, &saved); err != nil {
		return articles.ArticleStatus{}, fmt.Errorf("autosave Article of %s: %w", author.email, err)
	}
	return saved, nil
}

func (s *postSeeder) publishArticle(
	ctx context.Context, author postSeedUser, title, body, slug string, tags []common.OpeningTagOID,
) (articles.ArticleID, error) {
	saved, err := s.writeArticle(ctx, author, title, body, tags)
	if err != nil {
		return "", err
	}
	if err := s.hubPost(ctx, author.seededApplicant, "articles/set-slug", articles.SetArticleSlugRequest{
		ArticleID: saved.ArticleID, Slug: slug,
	}, http.StatusOK, nil); err != nil {
		return "", fmt.Errorf("set slug of %s: %w", author.email, err)
	}
	if err := s.hubPost(ctx, author.seededApplicant, "articles/publish", articles.PublishArticleRequest{
		ArticleID: saved.ArticleID, Revision: saved.Revision,
	}, http.StatusOK, nil); err != nil {
		return "", fmt.Errorf("publish Article of %s: %w", author.email, err)
	}
	return saved.ArticleID, nil
}
