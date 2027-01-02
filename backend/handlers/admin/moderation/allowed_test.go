package moderation

import (
	"slices"
	"testing"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
)

func TestAllowedActions(t *testing.T) {
	all := []string{
		"admin:view_moderation", "admin:moderate_content",
		"admin:delete_content", "admin:suspend_accounts",
	}
	type actions = []moderationspec.Action
	for _, test := range []struct {
		name        string
		targetType  string
		status      string
		openReports int32
		stored      contentState
		permissions []string
		want        actions
	}{
		{"reported post", "post", "visible", 1, contentShown, all,
			actions{moderationspec.ActionDismissReports, moderationspec.ActionHide}},
		{"viewer only", "post", "visible", 1, contentShown, all[:1], actions{}},
		{"removed post", "post", "visible", 1, contentGone, all,
			actions{moderationspec.ActionDismissReports}},
		{"hidden reply", "reply", "hidden", 0, contentHidden, all,
			actions{moderationspec.ActionRestore, moderationspec.ActionDelete}},
		{"hidden, cannot delete", "reply", "hidden", 0, contentHidden, all[:2],
			actions{moderationspec.ActionRestore}},
		{"hidden then removed", "article", "hidden", 0, contentGone, all, actions{}},
		{"deleted", "opening", "deleted", 0, contentGone, all, actions{}},
		{"account", "hub_user", "visible", 0, contentGone, all,
			actions{moderationspec.ActionSuspend}},
		{"suspended Org", "org", "suspended", 2, contentGone, all,
			actions{moderationspec.ActionDismissReports, moderationspec.ActionReinstate}},
		{"account without the permission", "org", "visible", 0, contentGone, all[:3],
			actions{}},
	} {
		got := allowedActions(caseRow{
			targetType: test.targetType, status: test.status,
			openReports: test.openReports,
		}, test.stored, test.permissions)
		if got == nil || !slices.Equal(got, test.want) {
			t.Errorf("%s: actions = %v, want %v", test.name, got, test.want)
		}
	}
}
