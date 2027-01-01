package posts

import "time"

// ArticleImage is an image that a text refers to, with a signed URL
// (ART-IMG-007).
type ArticleImage struct {
	ImageID string `json:"image_id"`
	URL     string `json:"url"`
	Width   int32  `json:"width"`
	Height  int32  `json:"height"`
}

// ArticleCard is what a Post of kind `article` carries in place of a body
// (ART-RD-002).
type ArticleCard struct {
	Slug             string         `json:"slug"`
	Title            string         `json:"title"`
	Excerpt          string         `json:"excerpt"`
	ExcerptTruncated bool           `json:"excerpt_truncated"`
	Images           []ArticleImage `json:"images"`
	ReadingMinutes   int32          `json:"reading_minutes"`
	UpdatedAt        time.Time      `json:"updated_at"`
}
