package db

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"

	"backend/internal/shardtest"
)

type repeatsHarness struct {
	*quotesHarness
}

func newRepeatsHarness(t *testing.T) *repeatsHarness {
	t.Helper()
	return &repeatsHarness{newQuotesHarness(t)}
}

func (h *repeatsHarness) repeat(author, owner pgtype.UUID, targetID string) (string, sqlc.InsertHubRepeatPostRow) {
	h.t.Helper()
	id := h.newID()
	row, err := h.q.InsertHubRepeatPost(h.ctx, sqlc.InsertHubRepeatPostParams{
		PostID: id, QuoteOwnerDid: owner, QuoteOwnerAddress: "owner",
		QuoteOwnerCountryShardID: 102, QuoteTargetID: targetID,
		AuthorHubUserDid: author, TenantID: "tenant-a",
		Since:    pgtype.Timestamptz{Time: time.Now().Add(-24 * time.Hour), Valid: true},
		CapLimit: 100,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if row.InsertedRows != row.AuditRows {
		h.t.Fatalf("audit rows = %d, want %d", row.AuditRows, row.InsertedRows)
	}
	return id, row
}

// cappedRepeat runs the insert with a cap the author already reached.
func (h *repeatsHarness) cappedRepeat(author, owner pgtype.UUID, targetID string) (string, sqlc.InsertHubRepeatPostRow) {
	h.t.Helper()
	id := h.newID()
	row, err := h.q.InsertHubRepeatPost(h.ctx, sqlc.InsertHubRepeatPostParams{
		PostID: id, QuoteOwnerDid: owner, QuoteOwnerAddress: "owner",
		QuoteOwnerCountryShardID: 102, QuoteTargetID: targetID,
		AuthorHubUserDid: author, TenantID: "tenant-a",
		Since:    pgtype.Timestamptz{Time: time.Now().Add(-24 * time.Hour), Valid: true},
		CapLimit: 1,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return id, row
}

func (h *repeatsHarness) remove(author pgtype.UUID, targetID string) (sqlc.RemoveHubRepeatRow, bool) {
	h.t.Helper()
	row, err := h.q.RemoveHubRepeat(h.ctx, sqlc.RemoveHubRepeatParams{
		AuthorHubUserDid: author, QuoteTargetID: targetID, TenantID: "tenant-a",
	})
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return row, false
		}
		h.t.Fatal(err)
	}
	return row, true
}

func (h *repeatsHarness) repeatCount(postID string) int32 {
	h.t.Helper()
	if _, err := h.q.ApplyHubPostCountDeltas(h.ctx,
		sqlc.ApplyHubPostCountDeltasParams{CountryShardID: shardtest.Number, Batch: 1000}); err != nil {
		h.t.Fatal(err)
	}
	var n int32
	if err := h.tx.QueryRow(h.ctx,
		`SELECT COALESCE(max(repeat_count), 0) FROM vetchium.hub_post_counters WHERE post_id = $1`, postID).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestHubRepeatInsertGateAndRemove(t *testing.T) {
	h := newRepeatsHarness(t)
	author, owner := h.user("rp-a1"), h.user("rp-o1")
	target := h.newID()

	id, row := h.repeat(author, owner, target)
	if row.InsertedRows != 1 || row.Version != 1 {
		t.Fatalf("first repeat = %+v", row)
	}
	live, err := h.q.GetHubLiveRepeat(h.ctx, sqlc.GetHubLiveRepeatParams{
		AuthorHubUserDid: author, QuoteTargetID: target})
	if err != nil || live.PostID != id {
		t.Fatalf("live repeat = %+v, %v", live, err)
	}

	// The unique index gates a second live Repeat of one original.
	if _, second := h.repeat(author, owner, target); second.InsertedRows != 0 || second.AuditRows != 0 {
		t.Fatalf("second repeat = %+v", second)
	}
	// Another author's Repeat of the same original is fine.
	if _, other := h.repeat(h.user("rp-a1b"), owner, target); other.InsertedRows != 1 {
		t.Fatalf("other author repeat = %+v", other)
	}
	// A Repeat counts toward the daily cap.
	var count int
	if err := h.tx.QueryRow(h.ctx,
		`SELECT count(*) FROM vetchium.hub_posts WHERE author_hub_user_did = $1`, author).Scan(&count); err != nil || count != 1 {
		t.Fatalf("count = %d, %v", count, err)
	}
	// At the cap the statement inserts nothing and says so (PST-POS-003).
	if _, capped := h.cappedRepeat(author, owner, h.newID()); !capped.CapReached || capped.InsertedRows != 0 {
		t.Fatalf("capped repeat = %+v", capped)
	}

	targets, err := h.q.ListHubLiveRepeatTargets(h.ctx, sqlc.ListHubLiveRepeatTargetsParams{
		AuthorHubUserDid: author, TargetIds: []string{target, h.newID()}})
	if err != nil || !slices.Equal(targets, []string{target}) {
		t.Fatalf("targets = %v, %v", targets, err)
	}

	removed, ok := h.remove(author, target)
	if !ok || removed.PostID != id || removed.Version != 2 || removed.AuditRows != 1 ||
		removed.QuoteOwnerDid != owner || removed.QuoteTargetID.String != target {
		t.Fatalf("removed = %+v, %v", removed, ok)
	}
	if _, ok := h.remove(author, target); ok {
		t.Fatal("second removal found a Repeat")
	}
	if _, err := h.q.GetHubLiveRepeat(h.ctx, sqlc.GetHubLiveRepeatParams{
		AuthorHubUserDid: author, QuoteTargetID: target}); err == nil {
		t.Fatal("removed Repeat is still live")
	}
	targets, err = h.q.ListHubLiveRepeatTargets(h.ctx, sqlc.ListHubLiveRepeatTargetsParams{
		AuthorHubUserDid: author, TargetIds: []string{target}})
	if err != nil || len(targets) != 0 {
		t.Fatalf("targets after removal = %v, %v", targets, err)
	}

	// A Repeat after an undo is a new row.
	again, row := h.repeat(author, owner, target)
	if row.InsertedRows != 1 || again == id {
		t.Fatalf("repeat after undo = %s %+v", again, row)
	}
}

func TestHubRepeatRowChecks(t *testing.T) {
	h := newRepeatsHarness(t)
	author, owner := h.user("rp-a2"), h.user("rp-o2")
	target := h.newID()
	insert := func(extra string) error {
		sp, err := h.tx.Begin(h.ctx)
		if err != nil {
			h.t.Fatal(err)
		}
		defer func() { _ = sp.Rollback(h.ctx) }()
		_, err = sp.Exec(h.ctx, `INSERT INTO vetchium.hub_posts
            (post_id, author_hub_user_did, kind, allow_replies, quote_target_type,
             quote_owner_principal_type, quote_owner_did, quote_owner_address,
             quote_owner_country_shard_id, quote_target_id`+extra,
			h.newID(), author, owner, target)
		return err
	}
	cases := map[string]string{
		"body":            `, body) VALUES ($1, $2, 'repeat', false, 'timeline_post', 'hub_user', $3, 'o', 101, $4, 'words')`,
		"tags":            `, tag_oids) VALUES ($1, $2, 'repeat', false, 'timeline_post', 'hub_user', $3, 'o', 101, $4, ARRAY['golang'])`,
		"replies":         `) VALUES ($1, $2, 'repeat', true, 'timeline_post', 'hub_user', $3, 'o', 101, $4)`,
		"opening":         `) VALUES ($1, $2, 'repeat', false, 'opening', 'hub_user', $3, 'o', 101, $4)`,
		"org owner":       `) VALUES ($1, $2, 'repeat', false, 'timeline_post', 'org', $3, 'o', 101, $4)`,
		"missing address": `) VALUES ($1, $2, 'repeat', false, 'timeline_post', 'hub_user', $3, NULL, 101, $4)`,
	}
	for name, extra := range cases {
		err := insert(extra)
		if err == nil || !strings.Contains(err.Error(), "check constraint") {
			t.Errorf("%s: err = %v, want a check violation", name, err)
		}
	}
	// The valid shape passes.
	if err := insert(`) VALUES ($1, $2, 'repeat', false, 'timeline_post', 'hub_user', $3, 'o', 101, $4)`); err != nil {
		t.Fatalf("valid repeat refused: %v", err)
	}
}

func TestHubRepeatRowsAreHiddenFromPostQueries(t *testing.T) {
	h := newRepeatsHarness(t)
	author, owner := h.user("rp-a3"), h.user("rp-o3")
	h.setPlan(author, "hub-silver-tier")
	target := h.newID()
	id, _ := h.repeat(author, owner, target)
	post, _ := h.create(author, "words")

	got, err := h.q.GetHubPostsByIDs(h.ctx, sqlc.GetHubPostsByIDsParams{
		AuthorHubUserDid: author, PostIds: []string{id, post}})
	if err != nil || len(got) != 1 || got[0].PostID != post {
		t.Fatalf("by ids = %+v, %v", got, err)
	}
	live, err := h.q.GetHubLivePostsByIDs(h.ctx,
		sqlc.GetHubLivePostsByIDsParams{PostIds: []string{id}})
	if err != nil || len(live) != 0 {
		t.Fatalf("live by ids = %+v, %v", live, err)
	}
	removed, err := h.q.RemoveHubPost(h.ctx, sqlc.RemoveHubPostParams{
		PostID: id, AuthorHubUserDid: author, TenantID: "tenant-a"})
	if err != nil || removed.RemovedRows != 0 {
		t.Fatalf("remove = %+v, %v", removed, err)
	}
	set, err := h.q.SetHubPostAllowReplies(h.ctx, sqlc.SetHubPostAllowRepliesParams{
		PostID: id, AuthorHubUserDid: author, AllowReplies: true, TenantID: "tenant-a"})
	if err != nil || set.UpdatedRows != 0 {
		t.Fatalf("set replies = %+v, %v", set, err)
	}
	edited := h.edit(author, id, 1, "words")
	if edited.UpdatedRows != 0 {
		t.Fatalf("edit = %+v", edited)
	}
	if _, err := h.q.GetHubPostEditState(h.ctx, sqlc.GetHubPostEditStateParams{
		PostID: id, AuthorHubUserDid: author, EntitledPlanOids: silverPlans}); err == nil {
		t.Fatal("edit state found a Repeat")
	}
	if _, err := h.q.GetHubPostForQuote(h.ctx, id); err == nil {
		t.Fatal("quote lookup found a Repeat")
	}
	if _, err := h.q.GetHubPostForReply(h.ctx, id); err == nil {
		t.Fatal("reply lookup found a Repeat")
	}
	if _, err := h.q.GetHubPostQuoteRefForRemoval(h.ctx, sqlc.GetHubPostQuoteRefForRemovalParams{
		PostID: id, AuthorHubUserDid: author}); err == nil {
		t.Fatal("quote removal ref found a Repeat")
	}
	latest, err := h.q.ListHubLatestLivePosts(h.ctx, sqlc.ListHubLatestLivePostsParams{
		AuthorHubUserDid: author, PageLimit: 10})
	if err != nil || len(latest) != 1 || latest[0].PostID != post {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	// The author's list keeps Repeats.
	list, err := h.q.ListHubPostsByAuthor(h.ctx, sqlc.ListHubPostsByAuthorParams{
		AuthorHubUserDid: author, PageLimit: 10})
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	kinds := []sqlc.VetchiumHubPostKind{list[0].Kind, list[1].Kind}
	if !slices.Contains(kinds, sqlc.VetchiumHubPostKindRepeat) {
		t.Fatalf("kinds = %v", kinds)
	}
}

func TestHubPostRepeatRowsAndCounts(t *testing.T) {
	h := newRepeatsHarness(t)
	owner, repeater := h.user("rp-o4"), h.user("rp-r4")
	h.setPlan(owner, "hub-silver-tier")
	target, _ := h.create(owner, "original")
	repeatID := h.newID()
	record := func() int64 {
		n, err := h.q.InsertHubPostRepeat(h.ctx, sqlc.InsertHubPostRepeatParams{
			TargetPostID: target, RepeaterHubUserDid: repeater, RepeaterHandle: "rep",
			RepeaterCountryShardID: 101, RepeatPostID: repeatID,
		})
		if err != nil {
			h.t.Fatal(err)
		}
		return n
	}
	if record() != 1 || record() != 0 {
		t.Fatal("a redelivered event inserted a second row")
	}
	if err := h.q.InsertHubPostRepeatDelta(h.ctx, sqlc.InsertHubPostRepeatDeltaParams{PostID: target, Delta: 1}); err != nil {
		t.Fatal(err)
	}
	if got := h.repeatCount(target); got != 1 {
		t.Fatalf("count = %d", got)
	}
	del := func() int64 {
		n, err := h.q.DeleteHubPostRepeat(h.ctx, sqlc.DeleteHubPostRepeatParams{
			TargetPostID: target, RepeatPostID: repeatID})
		if err != nil {
			h.t.Fatal(err)
		}
		return n
	}
	if del() != 1 || del() != 0 {
		t.Fatal("delete did not report the missing row")
	}
	for range 2 {
		if err := h.q.InsertHubPostRepeatDelta(h.ctx, sqlc.InsertHubPostRepeatDeltaParams{PostID: target, Delta: -1}); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.repeatCount(target); got != 0 {
		t.Fatalf("count after decrements = %d, want 0", got)
	}
}

func TestHubPostRepeatCleanupDeletesInBatches(t *testing.T) {
	h := newRepeatsHarness(t)
	owner := h.user("rp-o5")
	h.setPlan(owner, "hub-silver-tier")
	target, _ := h.create(owner, "original")
	if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.hub_post_repeats
        (target_post_id, repeater_hub_user_did, repeater_handle,
         repeater_country_shard_id, repeat_post_id)
        SELECT $1, $2, 'rep', 101,
            substr(md5(g::text) || md5('x' || g::text), 1, 40)
        FROM generate_series(1, 5) AS g`, target, owner); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{2, 2, 1, 0} {
		n, err := h.q.DeleteHubPostRepeatsForCleanup(h.ctx, sqlc.DeleteHubPostRepeatsForCleanupParams{
			TargetPostID: target, Batch: 2})
		if err != nil || n != want {
			t.Fatalf("cleanup deleted %d, want %d, %v", n, want, err)
		}
	}
}

func TestHubMutedOrBlockedAmong(t *testing.T) {
	h := newRepeatsHarness(t)
	reader, muted, blocked, other := h.user("rp-r6"), h.user("rp-m6"), h.user("rp-b6"), h.user("rp-x6")
	h.mute(reader, muted, "muted")
	h.block(reader, blocked, "blocked")
	// Someone else's mute does not count.
	h.mute(other, h.user("rp-y6"), "other")
	stranger, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	// An owner who blocked the reader counts; a copy without the block does not.
	blocker, follower := h.user("rp-k6"), h.user("rp-f6")
	for owner, blockedByRemote := range map[pgtype.UUID]bool{blocker: true, follower: false} {
		if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.hub_relationship_copies
            (local_hub_user_did, remote_hub_user_did, remote_handle,
             remote_country_shard_id, blocked_by_remote)
            VALUES ($1, $2, 'owner', 102, $3)`, reader, owner, blockedByRemote); err != nil {
			t.Fatal(err)
		}
	}
	got, err := h.q.ListHubMutedOrBlockedAmong(h.ctx, sqlc.ListHubMutedOrBlockedAmongParams{
		ReaderHubUserDid: reader,
		Dids:             []pgtype.UUID{muted, blocked, other, stranger, blocker, follower}})
	if err != nil || len(got) != 3 || !slices.Contains(got, muted) ||
		!slices.Contains(got, blocked) || !slices.Contains(got, blocker) {
		t.Fatalf("muted or blocked = %v, %v", got, err)
	}
}
