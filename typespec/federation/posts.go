package federation

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
)

// HubPostReplyRegisterKind is the command the replier's home tenant sends to
// the post owner's tenant to register a reply (PST-RPL-005). Its authority
// principal is the post owner and its aggregate id is the post ID.
const HubPostReplyRegisterKind CommandKind = "hub-post-reply-register"

// AggregateHubReply versions hub-reply-edited and hub-reply-removed events by
// the reply's version. Its aggregate id is the reply ID.
const AggregateHubReply AggregateType = "hub_reply"

// AggregateHubPost versions hub-post-removed events by the post's version and
// hub-post-quoted events by the quote post's version, and hub-post-repeated
// events by the Repeat's version. Its aggregate id is the post ID.
const AggregateHubPost AggregateType = "hub_post"

type HubPostReplyRegisterPayload struct {
	PostID        hubposts.PostID  `json:"post_id"`
	ReplyID       hubposts.PostID  `json:"reply_id"`
	ParentReplyID *hubposts.PostID `json:"parent_reply_id,omitempty"`
	// ReplyToReplyID is a sub-reply of ParentReplyID (PST-RPL-017).
	ReplyToReplyID    *hubposts.PostID `json:"reply_to_reply_id,omitempty"`
	ReplierHubUserDID hub.HubUserDID   `json:"replier_hub_user_did"`
	ReplierHandle     hub.HubHandle    `json:"replier_handle"`
	Body              string           `json:"body"`
	CreatedAt         time.Time        `json:"created_at"`
}

// Normalize trims the body without touching storage the caller shares.
func (p *HubPostReplyRegisterPayload) Normalize() {
	p.Body = strings.TrimSpace(p.Body)
}

func (p HubPostReplyRegisterPayload) Validate() []string {
	fields := []string{}
	if !hubposts.IsPostID(p.PostID) {
		fields = append(fields, "post_id")
	}
	if !hubposts.IsPostID(p.ReplyID) {
		fields = append(fields, "reply_id")
	}
	if p.ParentReplyID != nil && !hubposts.IsPostID(*p.ParentReplyID) {
		fields = append(fields, "parent_reply_id")
	}
	if p.ReplyToReplyID != nil &&
		(!hubposts.IsPostID(*p.ReplyToReplyID) || p.ParentReplyID == nil) {
		fields = append(fields, "reply_to_reply_id")
	}
	if !hub.IsHubUserDID(p.ReplierHubUserDID) {
		fields = append(fields, "replier_hub_user_did")
	}
	if !hub.IsHubHandle(p.ReplierHandle) {
		fields = append(fields, "replier_handle")
	}
	if !hubposts.IsBody(p.Body) {
		fields = append(fields, "body")
	}
	if p.CreatedAt.IsZero() {
		fields = append(fields, "created_at")
	}
	return fields
}

// HubPostReplyRegisterResult is the stored `200` body of a successful
// hub-post-reply-register.
type HubPostReplyRegisterResult struct {
	ReplyID   hubposts.PostID `json:"reply_id"`
	CreatedAt time.Time       `json:"created_at"`
	// ReplyToHandle is the stored handle of the answered sub-reply's author
	// (PST-RPL-017).
	ReplyToHandle *hub.HubHandle `json:"reply_to_handle,omitempty"`
	// OnArticle says the post is an Article, whose replies have no age limit
	// (ART-RET-002).
	OnArticle bool `json:"on_article"`
}

// UnmarshalJSON refuses a result without on_article: reading it as false
// would let the purge delete a reply to an Article.
func (r *HubPostReplyRegisterResult) UnmarshalJSON(data []byte) error {
	type plain HubPostReplyRegisterResult
	var decoded struct {
		plain
		OnArticle *bool `json:"on_article"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if decoded.OnArticle == nil {
		return errors.New("hub-post-reply-register result has no on_article")
	}
	*r = HubPostReplyRegisterResult(decoded.plain)
	r.OnArticle = *decoded.OnArticle
	return nil
}

// HubReplyEditedKind is the event the reply author's tenant enqueues for the
// post owner's tenant, which updates the reply copy (PST-RPL-010). Aggregate
// type AggregateHubReply, aggregate id the reply ID, version the reply's
// version. It shares a watermark with HubReplyRemovedKind.
const HubReplyEditedKind EventKind = "hub-reply-edited"

type HubReplyEditedPayload struct {
	PostID   hubposts.PostID `json:"post_id"`
	ReplyID  hubposts.PostID `json:"reply_id"`
	Body     string          `json:"body"`
	Revision int32           `json:"revision"`
	// AuthorHubUserDID is the event's origin: the reply author.
	AuthorHubUserDID hub.HubUserDID `json:"author_hub_user_did"`
}

func (p HubReplyEditedPayload) Validate() []string {
	fields := []string{}
	if !hubposts.IsPostID(p.PostID) {
		fields = append(fields, "post_id")
	}
	if !hubposts.IsPostID(p.ReplyID) {
		fields = append(fields, "reply_id")
	}
	if !hubposts.IsBody(p.Body) {
		fields = append(fields, "body")
	}
	if p.Revision < 1 {
		fields = append(fields, "revision")
	}
	if !hub.IsHubUserDID(p.AuthorHubUserDID) {
		fields = append(fields, "author_hub_user_did")
	}
	return fields
}

// HubReplyRemovedKind is the event the reply author's tenant enqueues for the
// post owner's tenant, which clears the reply copy (PST-RPL-011). Aggregate
// as for HubReplyEditedKind.
const HubReplyRemovedKind EventKind = "hub-reply-removed"

type HubReplyRemovedPayload struct {
	PostID  hubposts.PostID `json:"post_id"`
	ReplyID hubposts.PostID `json:"reply_id"`
	// AuthorHubUserDID is the event's origin: the reply author.
	AuthorHubUserDID hub.HubUserDID `json:"author_hub_user_did"`
}

func (p HubReplyRemovedPayload) Validate() []string {
	fields := []string{}
	if !hubposts.IsPostID(p.PostID) {
		fields = append(fields, "post_id")
	}
	if !hubposts.IsPostID(p.ReplyID) {
		fields = append(fields, "reply_id")
	}
	if !hub.IsHubUserDID(p.AuthorHubUserDID) {
		fields = append(fields, "author_hub_user_did")
	}
	return fields
}

// HubPostRemovedKind is the event the post owner's tenant enqueues for each
// reply author after a post is removed (PST-RPL-013). Aggregate type
// AggregateHubPost, aggregate id the post ID, version the post's version.
const HubPostRemovedKind EventKind = "hub-post-removed"

type HubPostRemovedPayload struct {
	PostID hubposts.PostID `json:"post_id"`
	// OwnerHubUserDID is the event's origin: the post owner.
	OwnerHubUserDID hub.HubUserDID `json:"owner_hub_user_did"`
}

func (p HubPostRemovedPayload) Validate() []string {
	fields := []string{}
	if !hubposts.IsPostID(p.PostID) {
		fields = append(fields, "post_id")
	}
	if !hub.IsHubUserDID(p.OwnerHubUserDID) {
		fields = append(fields, "owner_hub_user_did")
	}
	return fields
}

// HubPostQuotedKind is the event the quoter's tenant enqueues for the target
// post owner's tenant, which records the quote (PST-QTE-005). Aggregate type
// AggregateHubPost, aggregate id the quote post ID, version the quote post's
// version. It shares a watermark with HubPostUnquotedKind (PST-QTE-007).
const HubPostQuotedKind EventKind = "hub-post-quoted"

type HubPostQuotedPayload struct {
	TargetPostID hubposts.PostID `json:"target_post_id"`
	QuotePostID  hubposts.PostID `json:"quote_post_id"`
	// QuoterHubUserDID is the event's origin: the quoter.
	QuoterHubUserDID hub.HubUserDID `json:"quoter_hub_user_did"`
	QuoterHandle     hub.HubHandle  `json:"quoter_handle"`
	CreatedAt        time.Time      `json:"created_at"`
}

func (p HubPostQuotedPayload) Validate() []string {
	fields := []string{}
	if !hubposts.IsPostID(p.TargetPostID) {
		fields = append(fields, "target_post_id")
	}
	if !hubposts.IsPostID(p.QuotePostID) {
		fields = append(fields, "quote_post_id")
	}
	if !hub.IsHubUserDID(p.QuoterHubUserDID) {
		fields = append(fields, "quoter_hub_user_did")
	}
	if !hub.IsHubHandle(p.QuoterHandle) {
		fields = append(fields, "quoter_handle")
	}
	if p.CreatedAt.IsZero() {
		fields = append(fields, "created_at")
	}
	return fields
}

// HubPostUnquotedKind is the event the quoter's tenant enqueues after a quote
// post is removed (PST-QTE-006). Aggregate as for HubPostQuotedKind.
const HubPostUnquotedKind EventKind = "hub-post-unquoted"

type HubPostUnquotedPayload struct {
	TargetPostID hubposts.PostID `json:"target_post_id"`
	QuotePostID  hubposts.PostID `json:"quote_post_id"`
	// QuoterHubUserDID is the event's origin: the quoter.
	QuoterHubUserDID hub.HubUserDID `json:"quoter_hub_user_did"`
}

func (p HubPostUnquotedPayload) Validate() []string {
	fields := []string{}
	if !hubposts.IsPostID(p.TargetPostID) {
		fields = append(fields, "target_post_id")
	}
	if !hubposts.IsPostID(p.QuotePostID) {
		fields = append(fields, "quote_post_id")
	}
	if !hub.IsHubUserDID(p.QuoterHubUserDID) {
		fields = append(fields, "quoter_hub_user_did")
	}
	return fields
}

// HubPostRepeatedKind is the event the repeater's tenant enqueues for the
// original owner's tenant, which counts the Repeat (PST-RPT-007). Aggregate
// type AggregateHubPost, aggregate id the Repeat's post ID, version the
// Repeat's version. It shares a watermark with HubPostUnrepeatedKind.
const HubPostRepeatedKind EventKind = "hub-post-repeated"

type HubPostRepeatedPayload struct {
	OriginalPostID hubposts.PostID `json:"original_post_id"`
	RepeatPostID   hubposts.PostID `json:"repeat_post_id"`
	// RepeaterHubUserDID is the event's origin: the repeater.
	RepeaterHubUserDID hub.HubUserDID `json:"repeater_hub_user_did"`
	RepeaterHandle     hub.HubHandle  `json:"repeater_handle"`
	CreatedAt          time.Time      `json:"created_at"`
}

func (p HubPostRepeatedPayload) Validate() []string {
	fields := []string{}
	if !hubposts.IsPostID(p.OriginalPostID) {
		fields = append(fields, "original_post_id")
	}
	if !hubposts.IsPostID(p.RepeatPostID) {
		fields = append(fields, "repeat_post_id")
	}
	if !hub.IsHubUserDID(p.RepeaterHubUserDID) {
		fields = append(fields, "repeater_hub_user_did")
	}
	if !hub.IsHubHandle(p.RepeaterHandle) {
		fields = append(fields, "repeater_handle")
	}
	if p.CreatedAt.IsZero() {
		fields = append(fields, "created_at")
	}
	return fields
}

// HubPostUnrepeatedKind is the event the repeater's tenant enqueues after it
// removes a Repeat (PST-RPT-005). Aggregate as for HubPostRepeatedKind.
const HubPostUnrepeatedKind EventKind = "hub-post-unrepeated"

type HubPostUnrepeatedPayload struct {
	OriginalPostID hubposts.PostID `json:"original_post_id"`
	RepeatPostID   hubposts.PostID `json:"repeat_post_id"`
	// RepeaterHubUserDID is the event's origin: the repeater.
	RepeaterHubUserDID hub.HubUserDID `json:"repeater_hub_user_did"`
}

func (p HubPostUnrepeatedPayload) Validate() []string {
	fields := []string{}
	if !hubposts.IsPostID(p.OriginalPostID) {
		fields = append(fields, "original_post_id")
	}
	if !hubposts.IsPostID(p.RepeatPostID) {
		fields = append(fields, "repeat_post_id")
	}
	if !hub.IsHubUserDID(p.RepeaterHubUserDID) {
		fields = append(fields, "repeater_hub_user_did")
	}
	return fields
}
