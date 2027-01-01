package main

import (
	"bytes"
	"image/png"
	"strings"
	"testing"

	"github.com/vetchium/src/typespec/hub/articles"
	"github.com/vetchium/src/typespec/hub/posts"
)

func TestSeedArticlesAreValid(t *testing.T) {
	body := seedArticleText
	for index, chart := range seedArticleImages {
		id := "00000000-0000-4000-8000-00000000000" + string(rune('1'+index))
		body = strings.ReplaceAll(body, chart.placeholder, id)
	}
	if got := len(articles.ArticleImageIDs(body)); got != 2 {
		t.Errorf("images = %d, want 2", got)
	}
	if strings.Contains(body, "{{") {
		t.Error("a placeholder is left in the text")
	}
	for title, text := range map[string]string{
		seedArticleTitle:     body,
		seedUnpublishedTitle: seedUnpublishedBody,
		seedDraftTitle:       seedDraftBody,
	} {
		if !articles.IsTitle(title) || !articles.IsBody(text) {
			t.Errorf("invalid Article %q", title)
		}
	}
	for _, slug := range []string{seedArticleSlug, seedUnpublishedSlug} {
		if !articles.IsSlug(slug) {
			t.Errorf("invalid slug %q", slug)
		}
	}
	for _, text := range []string{seedArticleReplyBody, seedArticleQuoteBody} {
		if !posts.IsBody(text) {
			t.Errorf("invalid body %q", text)
		}
	}
	request := articles.AutosaveArticleRequest{
		ArticleID: "0123456789abcdefghij0123456789abcdefghij", Revision: 1,
		Title: seedArticleTitle, Body: body, Tags: seedArticleTags,
	}
	if problems := request.Validate(); len(problems) != 0 {
		t.Errorf("autosave: %v", problems)
	}
}

func TestSeedChartsAreImages(t *testing.T) {
	for _, chart := range seedArticleImages {
		data, err := seedChart(chart.bars)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if size := decoded.Bounds().Size(); size.X != 1200 || size.Y != 600 {
			t.Errorf("size = %v", size)
		}
		if len(data) > articles.MaxImageBytes {
			t.Errorf("%d bytes", len(data))
		}
	}
}
