package common

import (
	"strings"
	"testing"
)

func TestModerationReasonCodes(t *testing.T) {
	if got := len(ModerationReasonCodes()); got != 16 {
		t.Errorf("decision codes = %d, want 16", got)
	}
	if got := len(ModerationReportReasonCodes()); got != 14 {
		t.Errorf("report codes = %d, want 14", got)
	}
	for _, code := range []ModerationReasonCode{
		ReasonRepeatedViolations, ReasonAuthorityOrder,
	} {
		if !IsModerationDecisionReasonCode(code) ||
			IsModerationReportReasonCode(code) {
			t.Errorf("%s must be an administrator code only", code)
		}
	}
	// A response may carry a code added later.
	if !IsModerationReasonCodeForm("V777") ||
		IsModerationDecisionReasonCode("V777") {
		t.Error("V777 is well formed and unknown")
	}
	for _, code := range []ModerationReasonCode{
		"", "V10", "V1010", "v101", "X101",
	} {
		if IsModerationReasonCodeForm(code) {
			t.Errorf("IsModerationReasonCodeForm(%q) = true", code)
		}
	}
}

func TestModerationReasonGroupOf(t *testing.T) {
	cases := map[ModerationReasonCode]ModerationReasonGroup{
		"V101": ReasonGroupSpamAndDeception, "V201": ReasonGroupHarmToPeople,
		"V301": ReasonGroupPlatformRules, "V401": ReasonGroupLegal,
		"V901": ReasonGroupOther,
	}
	for code, want := range cases {
		if got, ok := ModerationReasonGroupOf(code); !ok || got != want {
			t.Errorf("group of %s = %q, %v", code, got, ok)
		}
	}
	if _, ok := ModerationReasonGroupOf("V501"); ok {
		t.Error("V501 has no known group")
	}
}

func TestModerationTextLimits(t *testing.T) {
	cases := []struct {
		name  string
		valid func(string) bool
		max   int
	}{
		{"report note", func(s string) bool {
			return IsModerationReportNote(ModerationReportNote(s))
		}, 1000},
		{"author text", func(s string) bool {
			return IsModerationAuthorText(ModerationAuthorText(s))
		}, 1000},
		{"internal note", func(s string) bool {
			return IsModerationInternalNote(ModerationInternalNote(s))
		}, 2000},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if !test.valid("a") || !test.valid(strings.Repeat("é", test.max)) ||
				!test.valid(" "+strings.Repeat("a", test.max)+" ") {
				t.Error("refused a text within the limit")
			}
			for _, text := range []string{
				"", "   ", strings.Repeat("a", test.max+1), "a\x00b",
			} {
				if test.valid(text) {
					t.Errorf("accepted %d bytes", len(text))
				}
			}
		})
	}
}
