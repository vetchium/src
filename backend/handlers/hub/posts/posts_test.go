package posts

import (
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	subscriptionspec "github.com/vetchium/src/typespec/hub/subscriptions"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
)

func TestListKeyBindsOwner(t *testing.T) {
	t.Parallel()
	s := &hubruntime.Server{CredentialKey: [32]byte{1}}
	owner := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	other := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	signed, err := signListKey(s, owner, nil, "inner")
	if err != nil {
		t.Fatal(err)
	}
	if inner, ok := verifyListKey(s, owner, nil, signed); !ok || inner != "inner" {
		t.Fatalf("verify = %q, %v", inner, ok)
	}
	if _, ok := verifyListKey(s, other, nil, signed); ok {
		t.Fatal("a foreign owner accepted the key")
	}
	if _, ok := verifyListKey(s, owner, nil, signed+"x"); ok {
		t.Fatal("a tampered key was accepted")
	}
	if _, ok := verifyListKey(s, owner, nil, "inner"); ok {
		t.Fatal("an unsigned key was accepted")
	}
	// A key of one kind filter does not page the other (ART-RD-006).
	article := postsspec.KindArticle
	if _, ok := verifyListKey(s, owner, &article, signed); ok {
		t.Fatal("an unfiltered key paged the Article list")
	}
	filtered, err := signListKey(s, owner, &article, "inner")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := verifyListKey(s, owner, nil, filtered); ok {
		t.Fatal("an Article key paged the unfiltered list")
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

func listRepeat(id, original, ownerDID, handle string, at time.Time) postsspec.MeshPostListItem {
	return postsspec.MeshPostListItem{
		Type: postsspec.MeshPostListItemRepeat,
		Repeat: &postsspec.MeshRepeatItem{
			RepeatPostID: postsspec.PostID(id), CreatedAt: at,
			OriginalOwnerHubUserDID:     hubspec.HubUserDID(ownerDID),
			OriginalOwnerHandle:         hubspec.HubHandle(handle),
			OriginalOwnerCountryShardID: 102,
			OriginalPostID:              postsspec.PostID(original),
		},
	}
}

func TestRepeatRefsNameTheOriginalsInItemOrder(t *testing.T) {
	t.Parallel()
	at := time.Now().UTC()
	items := []postsspec.MeshPostListItem{
		{Type: postsspec.MeshPostListItemPost, Post: &postsspec.MeshPost{}},
		listRepeat(timelineID("r1"), timelineID("o1"), timelineDeuDID, "deu-author", at),
		listRepeat(timelineID("r2"), timelineID("o2"), timelineSgpDID, "sgp-author", at),
	}
	refs := repeatRefs(items)
	if len(refs) != 2 || refs[0].QuotePostID != postsspec.PostID(timelineID("o1")) ||
		refs[0].QuoterCountryShardID != 102 || refs[0].QuoterHandle != "deu-author" ||
		refs[1].QuotePostID != postsspec.PostID(timelineID("o2")) {
		t.Fatalf("refs = %+v", refs)
	}
}

// A Repeat becomes its original with repeated_by the profile owner; the list
// keeps item order and leaves out an original that did not answer or whose
// owner the viewer hid (PST-RPT-014).
func TestShapeListPostsKeepsOrderAndDropsMissingAndHiddenOriginals(t *testing.T) {
	t.Parallel()
	at := time.Now().UTC().Truncate(time.Microsecond)
	own := postsspec.Post{
		PostID: postsspec.PostID(timelineID("p")), Owner: postsspec.PostOwner{Handle: "profile"},
	}
	items := []postsspec.MeshPostListItem{
		listRepeat(timelineID("r1"), timelineID("o1"), timelineDeuDID, "deu-author", at),
		{Type: postsspec.MeshPostListItemPost, Post: &postsspec.MeshPost{Post: own}},
		listRepeat(timelineID("r2"), timelineID("o2"), timelineSgpDID, "sgp-author", at),
		listRepeat(timelineID("r3"), timelineID("o3"), timelineDownDID, "down-author", at),
		listRepeat(timelineID("r4"), timelineID("o4"), timelineSgpDID, "sgp-author", at),
	}
	found := map[postsspec.PostID]postsspec.Post{
		postsspec.PostID(timelineID("o1")): {
			PostID: postsspec.PostID(timelineID("o1")), Owner: postsspec.PostOwner{Handle: "deu-author"},
		},
		postsspec.PostID(timelineID("o3")): {
			PostID: postsspec.PostID(timelineID("o3")), Owner: postsspec.PostOwner{Handle: "down-author"},
		},
		postsspec.PostID(timelineID("o4")): {
			PostID: postsspec.PostID(timelineID("o4")), Owner: postsspec.PostOwner{Handle: "sgp-author"},
		},
	}
	hiddenDID, err := dbvalue.ParseUUID(timelineDownDID)
	if err != nil {
		t.Fatal(err)
	}
	posts, known := shapeListPosts(items, found,
		map[pgtype.UUID]bool{hiddenDID: true}, "profile",
		userLocation{did: timelineViewerDID, tenant: "sgp"}, testShards(t).Tenant)
	order := []string{}
	for _, post := range posts {
		order = append(order, string(post.PostID))
	}
	// o2 did not answer and o3's owner is hidden.
	if want := []string{timelineID("o1"), timelineID("p"), timelineID("o4")}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	if posts[0].RepeatedBy == nil || posts[0].RepeatedBy.Handle != "profile" ||
		!posts[0].RepeatedBy.RepeatedAt.Equal(at) || posts[1].RepeatedBy != nil {
		t.Fatalf("repeated_by = %+v and %+v", posts[0].RepeatedBy, posts[1].RepeatedBy)
	}
	if known["deu-author"].tenant != "deu" || known["profile"].tenant != "sgp" {
		t.Fatalf("known = %+v", known)
	}
}
