package posts

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	subscriptionspec "github.com/vetchium/src/typespec/hub/subscriptions"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/db/sqlc"
	hubruntime "backend/internal/hub"
)

func TestListKeyBindsOwner(t *testing.T) {
	t.Parallel()
	s := &hubruntime.Server{CredentialKey: [32]byte{1}}
	owner := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	other := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	signed, err := signListKey(s, owner, "inner")
	if err != nil {
		t.Fatal(err)
	}
	if inner, ok := verifyListKey(s, owner, signed); !ok || inner != "inner" {
		t.Fatalf("verify = %q, %v", inner, ok)
	}
	if _, ok := verifyListKey(s, other, signed); ok {
		t.Fatal("a foreign owner accepted the key")
	}
	if _, ok := verifyListKey(s, owner, signed+"x"); ok {
		t.Fatal("a tampered key was accepted")
	}
	if _, ok := verifyListKey(s, owner, "inner"); ok {
		t.Fatal("an unsigned key was accepted")
	}
}

func TestEditProblemOrder(t *testing.T) {
	t.Parallel()
	live := sqlc.GetHubPostEditStateRow{
		Kind: sqlc.VetchiumHubPostKindPost, State: sqlc.VetchiumHubPostStateLive,
		Revision: 2, WindowOpen: true, PlanEntitled: true,
	}
	tests := []struct {
		name   string
		change func(*sqlc.GetHubPostEditStateRow)
		want   string
	}{
		{"removed", func(r *sqlc.GetHubPostEditStateRow) {
			r.State = sqlc.VetchiumHubPostStateRemoved
			r.WindowOpen = false
		}, hubproblem.HubPostNotFoundError.Type},
		{"window before revision", func(r *sqlc.GetHubPostEditStateRow) {
			r.WindowOpen = false
			r.Revision = 5
		}, hubproblem.HubPostEditClosedError.Type},
		{"revision before plan", func(r *sqlc.GetHubPostEditStateRow) {
			r.Revision = 5
			r.PlanEntitled = false
		}, hubproblem.HubPostConflictError.Type},
		{"plan", func(r *sqlc.GetHubPostEditStateRow) {
			r.PlanEntitled = false
		}, hubproblem.PlanRequiredError(subscriptionspec.SilverTier).Type},
		{"quote is never frozen", func(r *sqlc.GetHubPostEditStateRow) {
			r.Kind = sqlc.VetchiumHubPostKindQuote
			r.PlanEntitled = false
		}, hubproblem.HubPostConflictError.Type},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			state := live
			test.change(&state)
			got := editProblem(state, 2).ProblemDetails().Type
			if got != test.want {
				t.Errorf("editProblem = %q, want %q", got, test.want)
			}
		})
	}
}

func TestAllowRepliesDefaultsToTrue(t *testing.T) {
	t.Parallel()
	if !allowReplies(nil) {
		t.Error("allow_replies default is false")
	}
	closed, open := false, true
	if allowReplies(&closed) || !allowReplies(&open) {
		t.Error("allow_replies ignores the request")
	}
}

func TestTagOIDsStoreNullWhenNone(t *testing.T) {
	t.Parallel()
	if tagOIDs(nil) != nil || tagOIDs([]common.OpeningTagOID{}) != nil {
		t.Error("no tags must store NULL")
	}
	got := tagOIDs([]common.OpeningTagOID{"golang", "rust"})
	if len(got) != 2 || got[0] != "golang" || got[1] != "rust" {
		t.Errorf("tagOIDs = %v", got)
	}
}

func TestEntitledPlansStartAtSilver(t *testing.T) {
	t.Parallel()
	plans := entitledPlans()
	if len(plans) == 0 {
		t.Fatal("no entitled plans")
	}
	for _, plan := range plans {
		if plan == "hub-free-tier" {
			t.Errorf("free plan entitled: %v", plans)
		}
	}
}

func TestTagRefusalListsEachUnknownTag(t *testing.T) {
	t.Parallel()
	if tagRefusal(nil) != nil {
		t.Fatal("no unknown tags refused")
	}
	refusal := tagRefusal([]string{"no-such-tag", "other-tag"})
	if refusal == nil || refusal.ProblemDetails().Type != hubproblem.HubPostTagUnknownError(nil).Type ||
		refusal.ProblemDetails().Status != 422 {
		t.Fatalf("refusal = %v", refusal)
	}
	details, ok := refusal.(hubproblem.HubPostTagUnknownDetails)
	if !ok || len(details.UnknownTags) != 2 || details.UnknownTags[0] != "no-such-tag" {
		t.Fatalf("details = %#v", refusal)
	}
}
