package postwrite

import (
	"testing"

	"github.com/vetchium/src/typespec/common"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"
)

func TestTagOIDsStoreNullWhenNone(t *testing.T) {
	t.Parallel()
	if TagOIDs(nil) != nil || TagOIDs([]common.OpeningTagOID{}) != nil {
		t.Error("no tags must store NULL")
	}
	got := TagOIDs([]common.OpeningTagOID{"golang", "rust"})
	if len(got) != 2 || got[0] != "golang" || got[1] != "rust" {
		t.Errorf("TagOIDs = %v", got)
	}
}

func TestTagRefusalListsEachUnknownTag(t *testing.T) {
	t.Parallel()
	if tagRefusal(nil) != nil {
		t.Fatal("no unknown tags refused")
	}
	refusal := tagRefusal([]string{"no-such-tag", "other-tag"})
	if refusal == nil || refusal.ProblemDetails().Type !=
		hubproblem.HubPostTagUnknownError(nil).Type ||
		refusal.ProblemDetails().Status != 422 {
		t.Fatalf("refusal = %v", refusal)
	}
	details, ok := refusal.(hubproblem.HubPostTagUnknownDetails)
	if !ok || len(details.UnknownTags) != 2 ||
		details.UnknownTags[0] != "no-such-tag" {
		t.Fatalf("details = %#v", refusal)
	}
}
