package moderation

import (
	"slices"
	"strings"
	"testing"

	"github.com/vetchium/src/typespec/common"
)

const caseID ModerationCaseID = "01920000-0000-7000-8000-000000000001"

func ptr[T any](value T) *T { return &value }

type request interface {
	Validate() []string
}

func TestRequestValidation(t *testing.T) {
	longNote := common.ModerationInternalNote(strings.Repeat("a", 2001))
	decision := func(
		reason common.ModerationReasonCode, text *common.ModerationAuthorText,
	) ModerationDecisionRequest {
		return ModerationDecisionRequest{
			CaseID: caseID, Version: 1, ReasonCode: reason, AuthorText: text,
		}
	}
	text := func(value string) *common.ModerationAuthorText {
		return ptr(common.ModerationAuthorText(value))
	}
	cases := []struct {
		name string
		in   request
		want []string
	}{
		{"list defaults", ListModerationCasesRequest{}, []string{}},
		{"list filters", ListModerationCasesRequest{
			State: ptr(CaseClosed), ReasonCode: ptr(common.ModerationReasonCode("V777")),
			TargetType: ptr(common.ModerationTargetOrg), Status: ptr(StatusHidden),
			Limit: ptr(int32(MaxLimit)),
		}, []string{}},
		{"list refuses", ListModerationCasesRequest{
			State: ptr(CaseState("x")), ReasonCode: ptr(common.ModerationReasonCode("x")),
			TargetType: ptr(common.ModerationTargetType("x")),
			Status:     ptr(Status("x")), Limit: ptr(int32(MaxLimit + 1)),
		}, []string{"state", "target_type", "reason_code", "status", "limit"}},
		{"list limit zero", ListModerationCasesRequest{Limit: ptr(int32(0))},
			[]string{"limit"}},
		{"count", CountModerationCasesRequest{}, []string{}},
		{"get", GetModerationCaseRequest{CaseID: caseID}, []string{}},
		{"get refuses", GetModerationCaseRequest{CaseID: "x", Limit: ptr(int32(0))},
			[]string{"case_id", "limit"}},
		{"open", OpenModerationCaseRequest{Reference: "priya-k4m2"}, []string{}},
		{"open empty", OpenModerationCaseRequest{Reference: "  "},
			[]string{"reference"}},
		{"open longest", OpenModerationCaseRequest{
			Reference: ModerationReference(strings.Repeat("a", 2048)),
		}, []string{}},
		{"open too long", OpenModerationCaseRequest{
			Reference: ModerationReference(strings.Repeat("a", 2049)),
		}, []string{"reference"}},
		{"dismiss", DismissModerationReportsRequest{CaseID: caseID, Version: 1},
			[]string{}},
		{"dismiss refuses", DismissModerationReportsRequest{
			CaseID: "x", InternalNote: &longNote,
		}, []string{"case_id", "version", "internal_note"}},
		{"decision", decision(common.ReasonAuthorityOrder, nil), []string{}},
		{"decision unknown code", decision("V777", nil), []string{"reason_code"}},
		{"other without text", decision(common.ReasonOther, nil),
			[]string{"author_text"}},
		{"other with longest text",
			decision(common.ReasonOther, text(strings.Repeat("a", 1000))),
			[]string{}},
		{"text too long",
			decision(common.ReasonSpam, text(strings.Repeat("a", 1001))),
			[]string{"author_text"}},
		{"reversal", ModerationReversalRequest{CaseID: caseID, Version: 1},
			[]string{}},
		{"reversal refuses", ModerationReversalRequest{CaseID: caseID},
			[]string{"version"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if fields := test.in.Validate(); !slices.Equal(fields, test.want) {
				t.Errorf("Validate() = %v, want %v", fields, test.want)
			}
		})
	}
}
