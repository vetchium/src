package posts

import (
	"strings"
	"time"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/hub/profile"
)

// ThreadReplyState is how a reply shows in a thread for one viewer.
type ThreadReplyState string

const (
	ThreadReplyLive   ThreadReplyState = "live"
	ThreadReplyHidden ThreadReplyState = "hidden"
	// ThreadReplyPlaceholder has no body and shows only when the reply has
	// sub-replies (PST-THR-004).
	ThreadReplyPlaceholder ThreadReplyState = "placeholder"
)

func IsThreadReplyState(value ThreadReplyState) bool {
	switch value {
	case ThreadReplyLive, ThreadReplyHidden, ThreadReplyPlaceholder:
		return true
	default:
		return false
	}
}

// Reply is one reply in a thread. Body is nil for a placeholder.
type Reply struct {
	ReplyID       PostID           `json:"reply_id"`
	PostID        PostID           `json:"post_id"`
	ParentReplyID *PostID          `json:"parent_reply_id,omitempty"`
	AuthorHandle  hub.HubHandle    `json:"author_handle"`
	Body          *string          `json:"body,omitempty"`
	State         ThreadReplyState `json:"state"`
	ChildCount    int32            `json:"child_count"`
	Revision      int32            `json:"revision"`
	Edited        bool             `json:"edited"`
	CreatedAt     time.Time        `json:"created_at"`
	// BlockedByAuthor comes from the viewer's relationship copy
	// (PST-THR-010).
	BlockedByAuthor bool `json:"blocked_by_author"`
	// ReplyToHandle is the permanent handle of the author of the sub-reply
	// this one answers (PST-THR-014). Never a DID.
	ReplyToHandle *hub.HubHandle `json:"reply_to_handle,omitempty"`
	// SubReplies are the first sub-replies of a top-level reply in the
	// order of the list: the oldest, or with newest_first the newest
	// (PST-THR-013).
	SubReplies []Reply `json:"sub_replies,omitempty"`
	// Moderation is set only when the viewer wrote the reply and an
	// administrator hid it (MOD-PST-005).
	Moderation *common.ModerationLabel `json:"moderation,omitempty"`
}

func normalizeAddress(owner profile.ProfileAddress) profile.ProfileAddress {
	return profile.ProfileAddress(strings.TrimSpace(string(owner)))
}

// ReplyRequest carries the `Idempotency-Key` header beside this body.
type ReplyRequest struct {
	Owner         profile.ProfileAddress `json:"owner"`
	PostID        PostID                 `json:"post_id"`
	ParentReplyID *PostID                `json:"parent_reply_id,omitempty"`
	// ReplyToReplyID names the sub-reply of ParentReplyID this reply answers
	// (PST-RPL-017).
	ReplyToReplyID *PostID `json:"reply_to_reply_id,omitempty"`
	Body           string  `json:"body"`
}

func (r *ReplyRequest) Normalize() {
	r.Owner = normalizeAddress(r.Owner)
	r.Body = strings.TrimSpace(r.Body)
}

func (r ReplyRequest) Validate() []string {
	fields := []string{}
	if !profile.IsProfileAddress(r.Owner) {
		fields = append(fields, "owner")
	}
	if !IsPostID(r.PostID) {
		fields = append(fields, "post_id")
	}
	if r.ParentReplyID != nil && !IsPostID(*r.ParentReplyID) {
		fields = append(fields, "parent_reply_id")
	}
	if r.ReplyToReplyID != nil &&
		(!IsPostID(*r.ReplyToReplyID) || r.ParentReplyID == nil) {
		fields = append(fields, "reply_to_reply_id")
	}
	if !IsBody(r.Body) {
		fields = append(fields, "body")
	}
	return fields
}

type EditReplyRequest struct {
	ReplyID  PostID `json:"reply_id"`
	Body     string `json:"body"`
	Revision int32  `json:"revision"`
}

func (r *EditReplyRequest) Normalize() {
	r.Body = strings.TrimSpace(r.Body)
}

func (r EditReplyRequest) Validate() []string {
	fields := []string{}
	if !IsPostID(r.ReplyID) {
		fields = append(fields, "reply_id")
	}
	if !IsBody(r.Body) {
		fields = append(fields, "body")
	}
	if r.Revision < 1 {
		fields = append(fields, "revision")
	}
	return fields
}

type RemoveReplyRequest struct {
	ReplyID PostID `json:"reply_id"`
}

func (r *RemoveReplyRequest) Normalize() {}

func (r RemoveReplyRequest) Validate() []string {
	if !IsPostID(r.ReplyID) {
		return []string{"reply_id"}
	}
	return []string{}
}

// HideReplyRequest is the body of `/hide-reply` and `/unhide-reply`.
type HideReplyRequest struct {
	PostID  PostID `json:"post_id"`
	ReplyID PostID `json:"reply_id"`
}

func (r *HideReplyRequest) Normalize() {}

func (r HideReplyRequest) Validate() []string {
	fields := []string{}
	if !IsPostID(r.PostID) {
		fields = append(fields, "post_id")
	}
	if !IsPostID(r.ReplyID) {
		fields = append(fields, "reply_id")
	}
	return fields
}

type ListRepliesRequest struct {
	Owner         profile.ProfileAddress `json:"owner"`
	PostID        PostID                 `json:"post_id"`
	ParentReplyID *PostID                `json:"parent_reply_id,omitempty"`
	// FromReplyID starts the page at this reply of the list (PST-THR-009).
	FromReplyID *PostID `json:"from_reply_id,omitempty"`
	// NewestFirst lists newest first, not with FromReplyID (PST-THR-011).
	NewestFirst   bool                  `json:"newest_first,omitempty"`
	PaginationKey *common.PaginationKey `json:"pagination_key,omitempty"`
	Limit         *int32                `json:"limit,omitempty"`
	// SubReplyLimit is how many first sub-replies each top-level item
	// carries, 0 to MaxSubReplyLimit, oldest or with newest_first newest
	// (PST-THR-013).
	SubReplyLimit *int32 `json:"sub_reply_limit,omitempty"`
}

// MaxSubReplyLimit is the most sub-replies a top-level item carries.
const MaxSubReplyLimit = 3

func (r *ListRepliesRequest) Normalize() {
	r.Owner = normalizeAddress(r.Owner)
}

func (r ListRepliesRequest) EffectiveLimit() int32 {
	return effectiveLimit(r.Limit)
}

func (r ListRepliesRequest) Validate() []string {
	fields := []string{}
	if !profile.IsProfileAddress(r.Owner) {
		fields = append(fields, "owner")
	}
	if !IsPostID(r.PostID) {
		fields = append(fields, "post_id")
	}
	if r.ParentReplyID != nil && !IsPostID(*r.ParentReplyID) {
		fields = append(fields, "parent_reply_id")
	}
	fields = append(fields, validFrom(r.FromReplyID, r.PaginationKey)...)
	fields = append(fields, validOrder(r.NewestFirst, r.FromReplyID)...)
	fields = append(fields, validSubReplyLimit(r.SubReplyLimit, r.ParentReplyID)...)
	return append(fields, ValidPage(r.PaginationKey, r.Limit)...)
}

// EffectiveSubReplyLimit is the number of sub-replies each top-level item
// carries.
func (r ListRepliesRequest) EffectiveSubReplyLimit() int32 {
	return effectiveSubReplyLimit(r.SubReplyLimit)
}

func effectiveSubReplyLimit(limit *int32) int32 {
	if limit == nil {
		return 0
	}
	return *limit
}

// validSubReplyLimit refuses a limit outside 0 to MaxSubReplyLimit, and any
// limit on a sub-reply list (PST-THR-013).
func validSubReplyLimit(limit *int32, parent *PostID) []string {
	if limit != nil &&
		(*limit < 0 || *limit > MaxSubReplyLimit || parent != nil) {
		return []string{"sub_reply_limit"}
	}
	return nil
}

// validFrom checks a start reply. A page starts at it or after a key, never
// both.
func validFrom(from *PostID, key *common.PaginationKey) []string {
	if from != nil && (!IsPostID(*from) || key != nil) {
		return []string{"from_reply_id"}
	}
	return nil
}

// validOrder refuses a start reply on a newest-first list.
func validOrder(newestFirst bool, from *PostID) []string {
	if newestFirst && from != nil {
		return []string{"newest_first"}
	}
	return nil
}

type ListRepliesResponse struct {
	Replies           []Reply               `json:"replies"`
	NextPaginationKey *common.PaginationKey `json:"next_pagination_key,omitempty"`
}

type AuthorReplyState string

const (
	AuthorReplyLive        AuthorReplyState = "live"
	AuthorReplyPostRemoved AuthorReplyState = "post_removed"
)

func IsAuthorReplyState(value AuthorReplyState) bool {
	return value == AuthorReplyLive || value == AuthorReplyPostRemoved
}

// AuthorReply is a reply as the Replies tab shows it. It never holds post
// words (PST-TAB-003).
type AuthorReply struct {
	ReplyID         PostID        `json:"reply_id"`
	PostID          PostID        `json:"post_id"`
	PostOwnerHandle hub.HubHandle `json:"post_owner_handle"`
	// Body is nil when State is post_removed (PST-TAB-002).
	Body      *string          `json:"body,omitempty"`
	State     AuthorReplyState `json:"state"`
	Edited    bool             `json:"edited"`
	CreatedAt time.Time        `json:"created_at"`
	// Moderation is set only on the author's own tab, for a hidden reply
	// (MOD-PST-006).
	Moderation *common.ModerationLabel `json:"moderation,omitempty"`
}

// LocateReplyRequest names one reply of one post, for a reply link
// (PST-THR-009).
type LocateReplyRequest struct {
	Owner   profile.ProfileAddress `json:"owner"`
	PostID  PostID                 `json:"post_id"`
	ReplyID PostID                 `json:"reply_id"`
}

func (r *LocateReplyRequest) Normalize() {
	r.Owner = normalizeAddress(r.Owner)
}

func (r LocateReplyRequest) Validate() []string {
	fields := []string{}
	if !profile.IsProfileAddress(r.Owner) {
		fields = append(fields, "owner")
	}
	if !IsPostID(r.PostID) {
		fields = append(fields, "post_id")
	}
	if !IsPostID(r.ReplyID) {
		fields = append(fields, "reply_id")
	}
	return fields
}

type LocateReplyResponse struct {
	ReplyID       PostID  `json:"reply_id"`
	ParentReplyID *PostID `json:"parent_reply_id,omitempty"`
}

type ListAuthorRepliesRequest struct {
	Owner         profile.ProfileAddress `json:"owner"`
	PaginationKey *common.PaginationKey  `json:"pagination_key,omitempty"`
	Limit         *int32                 `json:"limit,omitempty"`
}

func (r *ListAuthorRepliesRequest) Normalize() {
	r.Owner = normalizeAddress(r.Owner)
}

func (r ListAuthorRepliesRequest) EffectiveLimit() int32 {
	return effectiveLimit(r.Limit)
}

func (r ListAuthorRepliesRequest) Validate() []string {
	fields := []string{}
	if !profile.IsProfileAddress(r.Owner) {
		fields = append(fields, "owner")
	}
	return append(fields, ValidPage(r.PaginationKey, r.Limit)...)
}

type ListAuthorRepliesResponse struct {
	Replies           []AuthorReply         `json:"replies"`
	Muted             bool                  `json:"muted"`
	NextPaginationKey *common.PaginationKey `json:"next_pagination_key,omitempty"`
}
