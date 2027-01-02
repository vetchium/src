package federation

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/hub"
	hubmoderation "github.com/vetchium/src/typespec/hub/moderation"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
)

// HubReportSubmitKind is the command the reporter's home tenant sends to the
// tenant that holds the target (MOD-REP-006). Its authority principal is the
// Hub user or Org that owns the target.
const HubReportSubmitKind CommandKind = "hub-report-submit"

type HubReportSubmitPayload struct {
	Target             hubmoderation.ReportTarget   `json:"target"`
	ReasonCode         common.ModerationReasonCode  `json:"reason_code"`
	Note               *common.ModerationReportNote `json:"note,omitempty"`
	ReporterHubUserDID hub.HubUserDID               `json:"reporter_hub_user_did"`
	ReporterHandle     hub.HubHandle                `json:"reporter_handle"`
}

// Normalize trims without touching storage the caller shares.
func (p *HubReportSubmitPayload) Normalize() {
	p.Target = p.Target.Normalized()
	if p.Note != nil {
		note := common.ModerationReportNote(strings.TrimSpace(string(*p.Note)))
		p.Note = &note
	}
}

// Validate applies the rules of the Hub's report request again.
func (p HubReportSubmitPayload) Validate() []string {
	fields := hubmoderation.ReportRequest{
		Target: p.Target, ReasonCode: p.ReasonCode, Note: p.Note,
	}.Validate()
	if !hub.IsHubUserDID(p.ReporterHubUserDID) {
		fields = append(fields, "reporter_hub_user_did")
	}
	if !hub.IsHubHandle(p.ReporterHandle) {
		fields = append(fields, "reporter_handle")
	}
	return fields
}

// HubReportSubmitResult is the stored `200` body. It tells nothing.
type HubReportSubmitResult struct{}

// HubReplyModeratedKind is the event the reply author's tenant enqueues for
// the post owner's tenant (MOD-PST-004). Aggregate as for HubReplyEditedKind,
// whose watermark it shares.
const HubReplyModeratedKind EventKind = "hub-reply-moderated"

type HubReplyModeratedPayload struct {
	PostID  hubposts.PostID `json:"post_id"`
	ReplyID hubposts.PostID `json:"reply_id"`
	Hidden  bool            `json:"hidden"`
	// AuthorHubUserDID is the event's origin: the reply author.
	AuthorHubUserDID hub.HubUserDID `json:"author_hub_user_did"`
}

// UnmarshalJSON refuses a payload without hidden: reading it as false would
// restore a hidden reply.
func (p *HubReplyModeratedPayload) UnmarshalJSON(data []byte) error {
	type plain HubReplyModeratedPayload
	var decoded struct {
		plain
		Hidden *bool `json:"hidden"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if decoded.Hidden == nil {
		return errors.New("hub-reply-moderated payload has no hidden")
	}
	*p = HubReplyModeratedPayload(decoded.plain)
	p.Hidden = *decoded.Hidden
	return nil
}

func (p HubReplyModeratedPayload) Validate() []string {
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

// HubAccountModeratedKind is the event the user's home tenant enqueues to
// every country_shard number (MOD-USR-004).
const HubAccountModeratedKind EventKind = "hub-account-moderated"

// AggregateHubAccountModeration versions HubAccountModeratedKind. Its
// aggregate id is the user's DID and its version only grows.
const AggregateHubAccountModeration AggregateType = "hub_account_moderation"

type HubAccountModeratedPayload struct {
	HubUserDID hub.HubUserDID `json:"hub_user_did"`
	Handle     hub.HubHandle  `json:"handle"`
	// CountryShardID is the user's number.
	CountryShardID directory.CountryShardID `json:"country_shard_id"`
	Suspended      bool                     `json:"suspended"`
}

// UnmarshalJSON refuses a payload without suspended: reading it as false would
// reinstate a suspended user.
func (p *HubAccountModeratedPayload) UnmarshalJSON(data []byte) error {
	type plain HubAccountModeratedPayload
	var decoded struct {
		plain
		Suspended *bool `json:"suspended"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if decoded.Suspended == nil {
		return errors.New("hub-account-moderated payload has no suspended")
	}
	*p = HubAccountModeratedPayload(decoded.plain)
	p.Suspended = *decoded.Suspended
	return nil
}

func (p HubAccountModeratedPayload) Validate() []string {
	fields := []string{}
	if !hub.IsHubUserDID(p.HubUserDID) {
		fields = append(fields, "hub_user_did")
	}
	if !hub.IsHubHandle(p.Handle) {
		fields = append(fields, "handle")
	}
	if !directory.IsCountryShardID(p.CountryShardID) {
		fields = append(fields, "country_shard_id")
	}
	return fields
}
