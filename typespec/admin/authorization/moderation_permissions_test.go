package authorization

import (
	"slices"
	"testing"
)

func TestModerationPermissionsImplyView(t *testing.T) {
	for _, permission := range []AdminPermission{
		ModerateContent, DeleteContent, SuspendAccounts,
	} {
		if !slices.Equal(Implies(permission), []AdminPermission{ViewModeration}) {
			t.Errorf("Implies(%s) = %v", permission, Implies(permission))
		}
	}
	if len(Implies(ViewModeration)) != 0 {
		t.Errorf("Implies(ViewModeration) = %v", Implies(ViewModeration))
	}
	got := EffectivePermissions([]AdminPermissionID{
		"admin:delete_content", "admin:suspend_accounts",
	})
	want := []AdminPermissionID{
		"admin:delete_content", "admin:suspend_accounts",
		"admin:view_moderation",
	}
	if !slices.Equal(got, want) {
		t.Errorf("EffectivePermissions() = %v, want %v", got, want)
	}
}
