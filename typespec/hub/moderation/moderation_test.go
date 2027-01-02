package moderation

import (
	"slices"
	"strings"
	"testing"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/hub/profile"
	"github.com/vetchium/src/typespec/orgs"
)

const (
	address profile.ProfileAddress = "priya-k4m2"
	postID  posts.PostID           = "0123456789abcdefghij0123456789abcdefghij"
)

func ptr[T any](value T) *T { return &value }

func validTargets() []ReportTarget {
	domain := ptr(orgs.OrgDomain("example.com"))
	number := ptr(openings.OpeningNumber(1))
	return []ReportTarget{
		{Type: common.ModerationTargetPost, Owner: ptr(address), PostID: ptr(postID)},
		{Type: common.ModerationTargetArticle, Owner: ptr(address), PostID: ptr(postID)},
		{Type: common.ModerationTargetReply, Owner: ptr(address), PostID: ptr(postID),
			ReplyID: ptr(postID)},
		{Type: common.ModerationTargetOpening, Domain: domain, OpeningNumber: number},
		{Type: common.ModerationTargetHubUser, Address: ptr(address)},
		{Type: common.ModerationTargetOrg, Domain: domain},
	}
}

// members sets or clears one member of a target, so a test can remove a needed
// one and add one the type does not have.
var members = map[string]func(*ReportTarget, bool){
	"owner": func(t *ReportTarget, set bool) { t.Owner = pick(set, address) },
	"post_id": func(t *ReportTarget, set bool) {
		t.PostID = pick(set, postID)
	},
	"reply_id": func(t *ReportTarget, set bool) {
		t.ReplyID = pick(set, postID)
	},
	"domain": func(t *ReportTarget, set bool) {
		t.Domain = pick(set, orgs.OrgDomain("example.com"))
	},
	"opening_number": func(t *ReportTarget, set bool) {
		t.OpeningNumber = pick(set, openings.OpeningNumber(1))
	},
	"address": func(t *ReportTarget, set bool) { t.Address = pick(set, address) },
}

func pick[T any](set bool, value T) *T {
	if set {
		return &value
	}
	return nil
}

func has(target ReportTarget, name string) bool {
	return map[string]bool{
		"owner": target.Owner != nil, "post_id": target.PostID != nil,
		"reply_id": target.ReplyID != nil, "domain": target.Domain != nil,
		"opening_number": target.OpeningNumber != nil,
		"address":        target.Address != nil,
	}[name]
}

func TestReportTargetMembers(t *testing.T) {
	for _, target := range validTargets() {
		if fields := target.Validate(); len(fields) != 0 {
			t.Errorf("%s: %v", target.Type, fields)
		}
		for name, set := range members {
			changed := target
			set(&changed, !has(target, name))
			want := []string{"target." + name}
			if fields := changed.Validate(); !slices.Equal(fields, want) {
				t.Errorf("%s with %s flipped: %v", target.Type, name, fields)
			}
		}
	}
	unknown := ReportTarget{Type: "message"}
	if fields := unknown.Validate(); !slices.Equal(fields, []string{"target.type"}) {
		t.Errorf("unknown type: %v", fields)
	}
}

func TestReportRequestReasonAndNote(t *testing.T) {
	note := func(text string) *common.ModerationReportNote {
		return ptr(common.ModerationReportNote(text))
	}
	cases := []struct {
		name   string
		reason common.ModerationReasonCode
		note   *common.ModerationReportNote
		want   []string
	}{
		{"no note", common.ReasonSpam, nil, []string{}},
		{"longest note", common.ReasonSpam, note(strings.Repeat("a", 1000)),
			[]string{}},
		{"note too long", common.ReasonSpam, note(strings.Repeat("a", 1001)),
			[]string{"note"}},
		{"empty note", common.ReasonSpam, note("  "), []string{"note"}},
		{"other without note", common.ReasonOther, nil, []string{"note"}},
		{"other with note", common.ReasonOther, note("why"), []string{}},
		{"repeated violations", common.ReasonRepeatedViolations, nil,
			[]string{"reason_code"}},
		{"authority order", common.ReasonAuthorityOrder, nil,
			[]string{"reason_code"}},
		{"unknown code", "V777", nil, []string{"reason_code"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			request := ReportRequest{
				Target: validTargets()[0], ReasonCode: test.reason, Note: test.note,
			}
			request.Normalize()
			if fields := request.Validate(); !slices.Equal(fields, test.want) {
				t.Errorf("Validate() = %v, want %v", fields, test.want)
			}
		})
	}
}
