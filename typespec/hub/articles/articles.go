// Package articles holds the wire types of Hub Articles.
package articles

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/hub/profile"
)

// The limits of ART-LIM-001. No other code repeats these numbers.
const (
	MaxTitleLength = 200
	MaxBodyLength  = 200_000
	MaxSlugLength  = 80
	// MaxArticles is the most Articles of one user, every state.
	MaxArticles = 200
	// MaxImages is the most distinct images in one text.
	MaxImages   = 25
	MaxVersions = 10
	// MaxUnusedImages is the most unused images of one user.
	MaxUnusedImages = 50
	MaxImageBytes   = 8_388_608
	// ExcerptLength is the most code points of an excerpt (ART-RD-003).
	ExcerptLength = 1000
)

const (
	DefaultListLimit = 20
	MaxListLimit     = 50
)

type ArticleID = posts.PostID

type ArticleImage = posts.ArticleImage

type ArticleState string

const (
	StateDraft       ArticleState = "draft"
	StatePublished   ArticleState = "published"
	StateUnpublished ArticleState = "unpublished"
)

func IsArticleState(value ArticleState) bool {
	return value == StateDraft || value == StatePublished ||
		value == StateUnpublished
}

// IsTitle reports a trimmed title of at most 200 code points without a line
// break or U+0000. It can be empty, as in a working copy.
func IsTitle(value string) bool {
	return utf8.RuneCountInString(value) <= MaxTitleLength &&
		strings.TrimSpace(value) == value &&
		!strings.ContainsAny(value, "\x00\n\v\f\r\u0085\u2028\u2029")
}

// IsBody reports a text of at most 200,000 code points without U+0000. Its
// whitespace is kept, and it can be empty, as in a working copy.
func IsBody(value string) bool {
	return utf8.RuneCountInString(value) <= MaxBodyLength &&
		!strings.ContainsRune(value, 0)
}

// NormalizeSlug lowercases, then applies NFKC (ART-SLG-001). It uses the full
// case mapping, as JavaScript's toLowerCase does.
func NormalizeSlug(value string) string {
	// A Caser can hold state, so each call has its own.
	return norm.NFKC.String(cases.Lower(language.Und).String(value))
}

var slugPattern = regexp.MustCompile(
	`^[\p{L}\p{M}\p{Nd}]+(-[\p{L}\p{M}\p{Nd}]+)*$`,
)

// IsSlug reports 1 to 80 code points of letters, marks, and decimal digits in
// groups joined by single hyphens, equal to the normalized form, with no
// uppercase or titlecase letter and no zero-width character.
func IsSlug(value string) bool {
	if utf8.RuneCountInString(value) > MaxSlugLength ||
		!slugPattern.MatchString(value) || NormalizeSlug(value) != value {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool {
		// The two ignorable tables hold the letters and marks of no width.
		return unicode.In(r, unicode.Lu, unicode.Lt,
			unicode.Other_Default_Ignorable_Code_Point,
			unicode.Variation_Selector)
	})
}

var imageReference = regexp.MustCompile(
	`article-image:([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})`,
)

// ArticleImageIDs returns the distinct image IDs a text names, code blocks
// included, in order of first use (ART-IMG-001).
func ArticleImageIDs(body string) []string {
	ids := []string{}
	seen := map[string]bool{}
	for _, match := range imageReference.FindAllStringSubmatch(body, -1) {
		if !seen[match[1]] {
			seen[match[1]] = true
			ids = append(ids, match[1])
		}
	}
	return ids
}

type ArticleStatus struct {
	ArticleID ArticleID    `json:"article_id"`
	State     ArticleState `json:"state"`
	Slug      *string      `json:"slug,omitempty"`
	Revision  int32        `json:"revision"`
	// LatestVersion is 0 when there is no version.
	LatestVersion int32 `json:"latest_version"`
	// HasUnsavedChanges says the working copy differs from the newest version.
	HasUnsavedChanges bool       `json:"has_unsaved_changes"`
	UpdatedAt         time.Time  `json:"updated_at"`
	FirstPublishedAt  *time.Time `json:"first_published_at,omitempty"`
}

type MyArticle struct {
	ArticleStatus
	Title  string                 `json:"title"`
	Body   string                 `json:"body"`
	Tags   []common.OpeningTagOID `json:"tags,omitempty"`
	Images []ArticleImage         `json:"images"`
	// Moderation is set while an administrator hides the Article
	// (MOD-PST-006).
	Moderation *common.ModerationLabel `json:"moderation,omitempty"`
}

type MyArticleSummary struct {
	ArticleStatus
	Title      string                  `json:"title"`
	Moderation *common.ModerationLabel `json:"moderation,omitempty"`
}

type ArticleVersionSummary struct {
	Version   int32     `json:"version"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
}

type ArticleVersion struct {
	ArticleVersionSummary
	Body   string                 `json:"body"`
	Tags   []common.OpeningTagOID `json:"tags,omitempty"`
	Images []ArticleImage         `json:"images"`
}

type ArticleCounts struct {
	Draft       int32 `json:"draft"`
	Published   int32 `json:"published"`
	Unpublished int32 `json:"unpublished"`
	Limit       int32 `json:"limit"`
}

// Article is a published Article as a reader sees it (ART-RD-005). Post has
// kind `article`.
type Article struct {
	Post   posts.Post     `json:"post"`
	Body   string         `json:"body"`
	Images []ArticleImage `json:"images"`
}

type CreateArticleRequest struct {
	Title *string `json:"title,omitempty"`
}

func (r *CreateArticleRequest) Normalize() {
	if r.Title != nil {
		title := strings.TrimSpace(*r.Title)
		r.Title = &title
	}
}

func (r CreateArticleRequest) Validate() []string {
	if r.Title != nil && !IsTitle(*r.Title) {
		return []string{"title"}
	}
	return []string{}
}

type AutosaveArticleRequest struct {
	ArticleID ArticleID `json:"article_id"`
	Revision  int32     `json:"revision"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	// Tags absent or empty clears the tags.
	Tags []common.OpeningTagOID `json:"tags,omitempty"`
}

func (r *AutosaveArticleRequest) Normalize() {
	r.Title = strings.TrimSpace(r.Title)
}

func (r AutosaveArticleRequest) Validate() []string {
	fields := validRevision(r.ArticleID, r.Revision)
	if !IsTitle(r.Title) {
		fields = append(fields, "title")
	}
	if !IsBody(r.Body) || len(ArticleImageIDs(r.Body)) > MaxImages {
		fields = append(fields, "body")
	}
	return append(fields, posts.ValidTags(r.Tags)...)
}

func idFields(id ArticleID) []string {
	if !posts.IsPostID(id) {
		return []string{"article_id"}
	}
	return []string{}
}

func validRevision(id ArticleID, revision int32) []string {
	fields := idFields(id)
	if revision < 1 {
		fields = append(fields, "revision")
	}
	return fields
}

type SaveArticleVersionRequest struct {
	ArticleID ArticleID `json:"article_id"`
	Revision  int32     `json:"revision"`
}

func (r *SaveArticleVersionRequest) Normalize() {}

func (r SaveArticleVersionRequest) Validate() []string {
	return validRevision(r.ArticleID, r.Revision)
}

// SetArticleSlugRequest is not normalized: a slug that differs from its
// normalized form is refused (ART-SLG-001).
type SetArticleSlugRequest struct {
	ArticleID ArticleID `json:"article_id"`
	Slug      string    `json:"slug"`
}

func (r *SetArticleSlugRequest) Normalize() {}

func (r SetArticleSlugRequest) Validate() []string {
	fields := idFields(r.ArticleID)
	if !IsSlug(r.Slug) {
		fields = append(fields, "slug")
	}
	return fields
}

type PublishArticleRequest struct {
	ArticleID    ArticleID `json:"article_id"`
	Revision     int32     `json:"revision"`
	AllowReplies *bool     `json:"allow_replies,omitempty"`
}

func (r *PublishArticleRequest) Normalize() {}

func (r PublishArticleRequest) Validate() []string {
	return validRevision(r.ArticleID, r.Revision)
}

type UnpublishArticleRequest struct {
	ArticleID ArticleID `json:"article_id"`
}

func (r *UnpublishArticleRequest) Normalize() {}

func (r UnpublishArticleRequest) Validate() []string {
	return idFields(r.ArticleID)
}

type DeleteArticleRequest struct {
	ArticleID ArticleID `json:"article_id"`
}

func (r *DeleteArticleRequest) Normalize() {}

func (r DeleteArticleRequest) Validate() []string {
	return idFields(r.ArticleID)
}

type ListMyArticlesRequest struct {
	State         *ArticleState         `json:"state,omitempty"`
	PaginationKey *common.PaginationKey `json:"pagination_key,omitempty"`
	Limit         *int32                `json:"limit,omitempty"`
}

func (r *ListMyArticlesRequest) Normalize() {}

func (r ListMyArticlesRequest) EffectiveLimit() int32 {
	if r.Limit == nil {
		return DefaultListLimit
	}
	return *r.Limit
}

func (r ListMyArticlesRequest) Validate() []string {
	fields := []string{}
	if r.State != nil && !IsArticleState(*r.State) {
		fields = append(fields, "state")
	}
	if r.PaginationKey != nil && !common.IsPaginationKey(*r.PaginationKey) {
		fields = append(fields, "pagination_key")
	}
	if r.Limit != nil && (*r.Limit < 1 || *r.Limit > MaxListLimit) {
		fields = append(fields, "limit")
	}
	return fields
}

type ListMyArticlesResponse struct {
	Articles          []MyArticleSummary    `json:"articles"`
	NextPaginationKey *common.PaginationKey `json:"next_pagination_key,omitempty"`
}

type GetMyArticleRequest struct {
	ArticleID ArticleID `json:"article_id"`
}

func (r *GetMyArticleRequest) Normalize() {}

func (r GetMyArticleRequest) Validate() []string {
	return idFields(r.ArticleID)
}

type ListArticleVersionsRequest struct {
	ArticleID ArticleID `json:"article_id"`
}

func (r *ListArticleVersionsRequest) Normalize() {}

func (r ListArticleVersionsRequest) Validate() []string {
	return idFields(r.ArticleID)
}

type ListArticleVersionsResponse struct {
	Versions []ArticleVersionSummary `json:"versions"`
}

type GetArticleVersionRequest struct {
	ArticleID ArticleID `json:"article_id"`
	Version   int32     `json:"version"`
}

func (r *GetArticleVersionRequest) Normalize() {}

func (r GetArticleVersionRequest) Validate() []string {
	fields := idFields(r.ArticleID)
	if r.Version < 1 {
		fields = append(fields, "version")
	}
	return fields
}

type ImageContentType string

const (
	ImageJPEG ImageContentType = "image/jpeg"
	ImagePNG  ImageContentType = "image/png"
)

func IsImageContentType(value ImageContentType) bool {
	return value == ImageJPEG || value == ImagePNG
}

// UploadImageRequest is the binary upload. The handler must cap the HTTP
// request before constructing this value.
type UploadImageRequest struct {
	ContentType ImageContentType `json:"-"`
	Body        []byte           `json:"-"`
}

func (r *UploadImageRequest) Normalize() {}

func (r UploadImageRequest) Validate() []string {
	fields := []string{}
	if !IsImageContentType(r.ContentType) {
		fields = append(fields, "content_type")
	}
	if len(r.Body) == 0 || len(r.Body) > MaxImageBytes {
		fields = append(fields, "body")
	}
	return fields
}

type GetArticleRequest struct {
	Owner profile.ProfileAddress `json:"owner"`
	Slug  string                 `json:"slug"`
}

func (r *GetArticleRequest) Normalize() {
	r.Owner = profile.ProfileAddress(strings.TrimSpace(string(r.Owner)))
}

func (r GetArticleRequest) Validate() []string {
	fields := []string{}
	if !profile.IsProfileAddress(r.Owner) {
		fields = append(fields, "owner")
	}
	if !IsSlug(r.Slug) {
		fields = append(fields, "slug")
	}
	return fields
}
