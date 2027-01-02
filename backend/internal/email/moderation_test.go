package email

import (
	"strings"
	"testing"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/orgs"
)

func TestEveryLocaleNamesEveryModerationWord(t *testing.T) {
	var locales []string
	for _, locale := range hub.FrontendLocales() {
		locales = append(locales, string(locale))
	}
	for _, locale := range orgs.FrontendLocales() {
		locales = append(locales, string(locale))
	}
	items := []common.ModerationTargetType{
		common.ModerationTargetPost, common.ModerationTargetReply,
		common.ModerationTargetArticle, common.ModerationTargetOpening,
		common.ModerationTargetHubUser, common.ModerationTargetOrg,
	}
	for _, locale := range locales {
		words := moderationWords[locale]
		for _, code := range common.ModerationReasonCodes() {
			if words.reasons[code] == "" {
				t.Errorf("%s has no name for the code %s", locale, code)
			}
		}
		for _, item := range items {
			if words.items[item] == "" {
				t.Errorf("%s has no name for a %s", locale, item)
			}
		}
		for _, action := range []string{
			"hide", "restore", "delete", "suspend", "reinstate",
		} {
			if words.actions[action] == "" {
				t.Errorf("%s has no name for %s", locale, action)
			}
		}
	}
}

func TestModerationNoticeNamesItemActionCodeAndText(t *testing.T) {
	renderer, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	message, err := renderer.Render(ModerationDecision, "de-DE", TemplateData{
		ModerationItem:   common.ModerationTargetArticle,
		ModerationAction: "delete",
		ReasonCode:       common.ReasonSpam,
		AuthorText:       "Line <one>\nLine two",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Ihr Artikel", "Gelöscht", "V101 Spam", "Line <one>\nLine two",
	} {
		if !strings.Contains(message.TextBody, want) {
			t.Errorf("text body %q lacks %q", message.TextBody, want)
		}
	}
	if !strings.Contains(message.HTMLBody, "Line &lt;one&gt;") {
		t.Errorf("HTML body did not escape the text: %q", message.HTMLBody)
	}

	// MOD-RSN-004: a code this version cannot name shows alone, and a restore
	// has neither code nor text.
	message, err = renderer.Render(ModerationDecision, "en-US", TemplateData{
		ModerationItem: common.ModerationTargetPost, ModerationAction: "hide",
		ReasonCode: "V999",
	})
	if err != nil || !strings.Contains(message.TextBody, "Reason: V999\n") &&
		!strings.HasSuffix(message.TextBody, "Reason: V999") {
		t.Fatalf("unknown code rendered as %q, err = %v", message.TextBody, err)
	}
	message, err = renderer.Render(ModerationDecision, "en-US", TemplateData{
		ModerationItem: common.ModerationTargetPost, ModerationAction: "restore",
	})
	if err != nil || strings.Contains(message.TextBody, "Reason") ||
		strings.Contains(message.TextBody, "From Vetchium") {
		t.Fatalf("restore rendered as %q, err = %v", message.TextBody, err)
	}
}
