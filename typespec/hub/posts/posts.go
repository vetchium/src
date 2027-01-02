package posts

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/hub/profile"
)

const (
	// MaxPostTags is the most tags on a post or quote (PST-TAG-001).
	MaxPostTags  = 3
	DefaultLimit = 20
	MaxLimit     = 50
	// MaxBodyLength is the most code points in a post or reply body
	// (PST-GEN-003).
	MaxBodyLength = 512
)

type PostID string

type PostKind string

const (
	KindPost  PostKind = "post"
	KindQuote PostKind = "quote"
	// KindArticle is the post of a published Article. It has no body.
	KindArticle PostKind = "article"
)

// ValidListKind reports whether a list filter is absent or `article`, the only
// kind a list filters on (ART-RD-006).
func ValidListKind(kind *PostKind) bool {
	return kind == nil || *kind == KindArticle
}

var postIDPattern = regexp.MustCompile(`^[0-9a-v]{20}[0-9a-z]{20}$`)

func IsPostID(value PostID) bool {
	return postIDPattern.MatchString(string(value))
}

// IsBody reports trimmed text of 1 to 512 code points without U+0000, which
// PostgreSQL text cannot hold.
func IsBody(value string) bool {
	size := utf8.RuneCountInString(value)
	return size >= 1 && size <= MaxBodyLength &&
		strings.TrimSpace(value) == value && !strings.ContainsRune(value, 0)
}

// ValidTags reports `tags` and `tags.<index>` for a malformed OID, a repeat,
// or more than MaxPostTags (PST-TAG-002).
func ValidTags(tags []common.OpeningTagOID) []string {
	fields := []string{}
	if len(tags) > MaxPostTags {
		fields = append(fields, "tags")
	}
	seen := map[common.OpeningTagOID]bool{}
	for index, tag := range tags {
		if !common.IsOpeningTagOID(tag) || seen[tag] {
			fields = append(fields, fmt.Sprintf("tags.%d", index))
		}
		seen[tag] = true
	}
	return fields
}

// PostOwner holds card fields read from the owner's tenant at read time.
type PostOwner struct {
	Handle      hub.HubHandle       `json:"handle"`
	Alias       *directory.HubAlias `json:"alias,omitempty"`
	DisplayName common.DisplayName  `json:"display_name"`
	PictureURL  *string             `json:"picture_url,omitempty"`
}

// RepeatedBy names the user whose Repeat put a post into an item.
type RepeatedBy struct {
	Handle     hub.HubHandle `json:"handle"`
	RepeatedAt time.Time     `json:"repeated_at"`
}

// Post is a timeline post or a quote. QuoteTarget is set when Kind is
// `quote`; Embed is the target as read at response time (PST-QTE-009).
type Post struct {
	PostID PostID    `json:"post_id"`
	Owner  PostOwner `json:"owner"`
	Kind   PostKind  `json:"kind"`
	// Body is empty, and left out, only when Kind is `article`.
	Body string `json:"body,omitempty"`
	// Article is set only when Kind is `article`.
	Article      *ArticleCard           `json:"article,omitempty"`
	AllowReplies bool                   `json:"allow_replies"`
	Tags         []common.OpeningTagOID `json:"tags,omitempty"`
	ReplyCount   int32                  `json:"reply_count"`
	QuoteCount   int32                  `json:"quote_count"`
	// RepeatCount counts live Repeats, kept in the owner's tenant
	// (PST-RPT-008).
	RepeatCount int32      `json:"repeat_count"`
	Revision    int32      `json:"revision"`
	Edited      bool       `json:"edited"`
	CreatedAt   time.Time  `json:"created_at"`
	EditedAt    *time.Time `json:"edited_at,omitempty"`
	// BlockedByOwner comes from the viewer's relationship copy (PST-REL-008).
	BlockedByOwner bool `json:"blocked_by_owner"`
	// ViewerRepeated says the viewer's tenant holds a live Repeat of this post
	// by the viewer (PST-RPT-008).
	ViewerRepeated bool `json:"viewer_repeated"`
	// RepeatedBy is set on a Timeline or Posts-tab item that is a Repeat
	// (PST-RPT-013).
	RepeatedBy *RepeatedBy `json:"repeated_by,omitempty"`

	QuoteTarget *QuoteTarget `json:"quote_target,omitempty"`
	Embed       *PostEmbed   `json:"embed,omitempty"`
	// Moderation is set only on the author's own read of a hidden post
	// (MOD-PST-006).
	Moderation *common.ModerationLabel `json:"moderation,omitempty"`
}

type CreatePostRequest struct {
	Body         string                 `json:"body"`
	AllowReplies *bool                  `json:"allow_replies,omitempty"`
	Tags         []common.OpeningTagOID `json:"tags,omitempty"`
}

func (r *CreatePostRequest) Normalize() {
	r.Body = strings.TrimSpace(r.Body)
}

func (r CreatePostRequest) Validate() []string {
	fields := []string{}
	if !IsBody(r.Body) {
		fields = append(fields, "body")
	}
	return append(fields, ValidTags(r.Tags)...)
}

type EditPostRequest struct {
	PostID   PostID `json:"post_id"`
	Body     string `json:"body"`
	Revision int32  `json:"revision"`
	// Tags absent or empty clears the tags (PST-POS-006).
	Tags []common.OpeningTagOID `json:"tags,omitempty"`
}

func (r *EditPostRequest) Normalize() {
	r.Body = strings.TrimSpace(r.Body)
}

func (r EditPostRequest) Validate() []string {
	fields := []string{}
	if !IsPostID(r.PostID) {
		fields = append(fields, "post_id")
	}
	if !IsBody(r.Body) {
		fields = append(fields, "body")
	}
	if r.Revision < 1 {
		fields = append(fields, "revision")
	}
	return append(fields, ValidTags(r.Tags)...)
}

type RemovePostRequest struct {
	PostID PostID `json:"post_id"`
}

func (r *RemovePostRequest) Normalize() {}

func (r RemovePostRequest) Validate() []string {
	if !IsPostID(r.PostID) {
		return []string{"post_id"}
	}
	return []string{}
}

type SetPostRepliesRequest struct {
	PostID       PostID `json:"post_id"`
	AllowReplies bool   `json:"allow_replies"`
}

func (r *SetPostRepliesRequest) Normalize() {}

func (r SetPostRepliesRequest) Validate() []string {
	if !IsPostID(r.PostID) {
		return []string{"post_id"}
	}
	return []string{}
}

// ValidPage reports the invalid fields of a pagination key and limit.
func ValidPage(key *common.PaginationKey, limit *int32) []string {
	fields := []string{}
	if key != nil && !common.IsPaginationKey(*key) {
		fields = append(fields, "pagination_key")
	}
	if limit != nil && (*limit < 1 || *limit > MaxLimit) {
		fields = append(fields, "limit")
	}
	return fields
}

func effectiveLimit(limit *int32) int32 {
	if limit == nil {
		return DefaultLimit
	}
	return *limit
}

type ListPostsRequest struct {
	Owner         profile.ProfileAddress `json:"owner"`
	Kind          *PostKind              `json:"kind,omitempty"`
	PaginationKey *common.PaginationKey  `json:"pagination_key,omitempty"`
	Limit         *int32                 `json:"limit,omitempty"`
}

func (r *ListPostsRequest) Normalize() {
	r.Owner = profile.ProfileAddress(strings.TrimSpace(string(r.Owner)))
}

func (r ListPostsRequest) EffectiveLimit() int32 {
	return effectiveLimit(r.Limit)
}

func (r ListPostsRequest) Validate() []string {
	fields := []string{}
	if !profile.IsProfileAddress(r.Owner) {
		fields = append(fields, "owner")
	}
	if !ValidListKind(r.Kind) {
		fields = append(fields, "kind")
	}
	return append(fields, ValidPage(r.PaginationKey, r.Limit)...)
}

type GetPostRequest struct {
	Owner  profile.ProfileAddress `json:"owner"`
	PostID PostID                 `json:"post_id"`
}

func (r *GetPostRequest) Normalize() {
	r.Owner = profile.ProfileAddress(strings.TrimSpace(string(r.Owner)))
}

func (r GetPostRequest) Validate() []string {
	fields := []string{}
	if !profile.IsProfileAddress(r.Owner) {
		fields = append(fields, "owner")
	}
	if !IsPostID(r.PostID) {
		fields = append(fields, "post_id")
	}
	return fields
}

type ListPostsResponse struct {
	Posts             []Post                `json:"posts"`
	Muted             bool                  `json:"muted"`
	NextPaginationKey *common.PaginationKey `json:"next_pagination_key,omitempty"`
}
