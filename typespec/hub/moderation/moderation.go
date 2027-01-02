// Package moderation holds the Hub API wire types of reports.
package moderation

import (
	"strings"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/hub/profile"
	"github.com/vetchium/src/typespec/orgs"
)

// ReportTarget is the browser address of the reported item (MOD-REP-002). Type
// decides which of the other members are set; every other one is nil.
type ReportTarget struct {
	Type common.ModerationTargetType `json:"type"`
	// Owner is the post owner, also for a reply.
	Owner         *profile.ProfileAddress `json:"owner,omitempty"`
	PostID        *posts.PostID           `json:"post_id,omitempty"`
	ReplyID       *posts.PostID           `json:"reply_id,omitempty"`
	Domain        *orgs.OrgDomain         `json:"domain,omitempty"`
	OpeningNumber *openings.OpeningNumber `json:"opening_number,omitempty"`
	Address       *profile.ProfileAddress `json:"address,omitempty"`
}

// Normalized returns the target with its addresses and domain normalized,
// without touching storage the caller shares.
func (t ReportTarget) Normalized() ReportTarget {
	t.Owner = trimmedAddress(t.Owner)
	t.Address = trimmedAddress(t.Address)
	if t.Domain != nil {
		domain := orgs.NormalizeOrgDomain(*t.Domain)
		t.Domain = &domain
	}
	return t
}

func trimmedAddress(value *profile.ProfileAddress) *profile.ProfileAddress {
	if value == nil {
		return nil
	}
	trimmed := profile.ProfileAddress(strings.TrimSpace(string(*value)))
	return &trimmed
}

// Validate names the invalid members as `target.<member>`: a member the type
// needs and lacks or holds badly, and a member it does not have.
func (t ReportTarget) Validate() []string {
	var owner, postID, replyID, domain, number, address bool
	switch t.Type {
	case common.ModerationTargetPost, common.ModerationTargetArticle:
		owner, postID = true, true
	case common.ModerationTargetReply:
		owner, postID, replyID = true, true, true
	case common.ModerationTargetOpening:
		domain, number = true, true
	case common.ModerationTargetHubUser:
		address = true
	case common.ModerationTargetOrg:
		domain = true
	default:
		return []string{"target.type"}
	}
	fields := []string{}
	check := func(name string, wanted, present, valid bool) {
		if wanted != present || (present && !valid) {
			fields = append(fields, "target."+name)
		}
	}
	check("owner", owner, t.Owner != nil,
		t.Owner != nil && profile.IsProfileAddress(*t.Owner))
	check("post_id", postID, t.PostID != nil,
		t.PostID != nil && posts.IsPostID(*t.PostID))
	check("reply_id", replyID, t.ReplyID != nil,
		t.ReplyID != nil && posts.IsPostID(*t.ReplyID))
	check("domain", domain, t.Domain != nil,
		t.Domain != nil && orgs.IsOrgDomain(*t.Domain))
	check("opening_number", number, t.OpeningNumber != nil,
		t.OpeningNumber != nil && *t.OpeningNumber >= 1)
	check("address", address, t.Address != nil,
		t.Address != nil && profile.IsProfileAddress(*t.Address))
	return fields
}

// ReportRequest carries the `Idempotency-Key` header beside this body.
type ReportRequest struct {
	Target     ReportTarget                 `json:"target"`
	ReasonCode common.ModerationReasonCode  `json:"reason_code"`
	Note       *common.ModerationReportNote `json:"note,omitempty"`
}

func (r *ReportRequest) Normalize() {
	r.Target = r.Target.Normalized()
	if r.Note != nil {
		note := common.ModerationReportNote(strings.TrimSpace(string(*r.Note)))
		r.Note = &note
	}
}

func (r ReportRequest) Validate() []string {
	fields := r.Target.Validate()
	if !common.IsModerationReportReasonCode(r.ReasonCode) {
		fields = append(fields, "reason_code")
	}
	if (r.Note == nil && r.ReasonCode == common.ReasonOther) ||
		(r.Note != nil && !common.IsModerationReportNote(*r.Note)) {
		fields = append(fields, "note")
	}
	return fields
}
