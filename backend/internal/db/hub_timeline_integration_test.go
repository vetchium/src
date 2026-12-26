package db

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/postid"

	"backend/internal/shardtest"
)

// timelineEntry inserts one entry for the reader and returns its post ID.
func (h *postsHarness) timelineEntry(reader, author pgtype.UUID, at time.Time) string {
	h.t.Helper()
	id, err := postid.New()
	if err != nil {
		h.t.Fatal(err)
	}
	h.timelineEntryWithID(reader, author, id, at)
	return id
}

func (h *postsHarness) timelineEntryWithID(reader, author pgtype.UUID, id string, at time.Time) int64 {
	h.t.Helper()
	rows, err := h.q.InsertHubTimelineEntry(h.ctx, sqlc.InsertHubTimelineEntryParams{
		ReaderHubUserDid: reader, AuthorHubUserDid: author,
		AuthorHandle: "author-handle", AuthorTenantID: "tenant-b",
		PostID: id, EntryAt: pgtype.Timestamptz{Time: at, Valid: true},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func (h *postsHarness) timelineCount(reader pgtype.UUID) int {
	h.t.Helper()
	var n int
	if err := h.tx.QueryRow(h.ctx,
		`SELECT count(*) FROM vetchium.hub_timeline_entries WHERE reader_hub_user_did = $1`,
		reader).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestHubTimelineInsertTwiceIsOneRow(t *testing.T) {
	h := newPostsHarness(t)
	reader, author := h.user("tl-r1"), h.user("tl-a1")
	id, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if rows := h.timelineEntryWithID(reader, author, id, now); rows != 1 {
		t.Fatalf("first insert rows = %d", rows)
	}
	if rows := h.timelineEntryWithID(reader, author, id, now); rows != 0 {
		t.Fatalf("repeat insert rows = %d", rows)
	}
	if n := h.timelineCount(reader); n != 1 {
		t.Fatalf("count = %d", n)
	}
	// The backfill skips the entry that exists and adds the other.
	other, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := h.q.InsertHubTimelineEntries(h.ctx, sqlc.InsertHubTimelineEntriesParams{
		ReaderHubUserDid: reader, AuthorHubUserDid: author,
		AuthorHandle: "author-handle", AuthorTenantID: "tenant-b",
		PostIds:  []string{id, other},
		EntryAts: []pgtype.Timestamptz{{Time: now, Valid: true}, {Time: now.Add(-time.Minute), Valid: true}},
	})
	if err != nil || rows != 1 {
		t.Fatalf("backfill rows = %d, %v", rows, err)
	}
}

func TestHubTimelineTrimKeepsNewest(t *testing.T) {
	h := newPostsHarness(t)
	reader, author := h.user("tl-r2"), h.user("tl-a2")
	base := time.Now().UTC().Add(-time.Hour)
	var newest string
	for i := 0; i < 1003; i++ {
		id := h.timelineEntry(reader, author, base.Add(time.Duration(i)*time.Second))
		if i == 1002 {
			newest = id
		}
	}
	deleted, err := h.q.DeleteHubTimelineEntriesBeyondNewest(h.ctx,
		sqlc.DeleteHubTimelineEntriesBeyondNewestParams{
			ReaderHubUserDid: reader, Keep: 1000, Batch: 1000})
	if err != nil || deleted != 3 {
		t.Fatalf("trim deleted %d, %v", deleted, err)
	}
	if n := h.timelineCount(reader); n != 1000 {
		t.Fatalf("count = %d", n)
	}
	rows, err := h.q.ListHubTimelineEntries(h.ctx, sqlc.ListHubTimelineEntriesParams{
		ReaderHubUserDid: reader, PageLimit: 1})
	if err != nil || len(rows) != 1 || rows[0].PostID != newest {
		t.Fatalf("newest = %+v, %v", rows, err)
	}
	if again, err := h.q.DeleteHubTimelineEntriesBeyondNewest(h.ctx,
		sqlc.DeleteHubTimelineEntriesBeyondNewestParams{
			ReaderHubUserDid: reader, Keep: 1000, Batch: 1000}); err != nil || again != 0 {
		t.Fatalf("second trim deleted %d, %v", again, err)
	}
}

func TestHubTimelineDeleteByAuthor(t *testing.T) {
	h := newPostsHarness(t)
	reader, a, b := h.user("tl-r3"), h.user("tl-a3"), h.user("tl-b3")
	now := time.Now().UTC()
	h.timelineEntry(reader, a, now)
	h.timelineEntry(reader, a, now.Add(-time.Second))
	h.timelineEntry(reader, b, now.Add(-2*time.Second))
	deleted, err := h.q.DeleteHubTimelineEntriesByAuthor(h.ctx, sqlc.DeleteHubTimelineEntriesByAuthorParams{
		ReaderHubUserDid: reader, AuthorHubUserDid: a})
	if err != nil || deleted != 2 {
		t.Fatalf("deleted %d, %v", deleted, err)
	}
	if n := h.timelineCount(reader); n != 1 {
		t.Fatalf("count = %d", n)
	}
}

func TestHubTimelineKeysetWithEqualTimestamps(t *testing.T) {
	h := newPostsHarness(t)
	reader, author := h.user("tl-r4"), h.user("tl-a4")
	same := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	older := same.Add(-time.Second)
	ids := map[string]bool{}
	for i := 0; i < 3; i++ {
		ids[h.timelineEntry(reader, author, same)] = true
	}
	oldID := h.timelineEntry(reader, author, older)

	var seen []string
	var before sqlc.ListHubTimelineEntriesParams
	before.ReaderHubUserDid = reader
	before.PageLimit = 2
	for pages := 0; pages < 5; pages++ {
		rows, err := h.q.ListHubTimelineEntries(h.ctx, before)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			seen = append(seen, row.PostID)
		}
		last := rows[len(rows)-1]
		before.BeforeCreatedAt = last.EntryAt
		before.BeforePostID = pgtype.Text{String: last.PostID, Valid: true}
	}
	if len(seen) != 4 || seen[3] != oldID {
		t.Fatalf("seen = %v, want 4 ending with %s", seen, oldID)
	}
	top := seen[:3]
	if !slices.IsSortedFunc(top, func(a, b string) int { return -compareStrings(a, b) }) {
		t.Fatalf("equal timestamps are not ordered by post ID descending: %v", top)
	}
	for _, id := range top {
		if !ids[id] {
			t.Fatalf("unexpected id %s", id)
		}
	}
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func TestHubTimelineOldRowDeletesStopAtTheLimit(t *testing.T) {
	h := newPostsHarness(t)
	reader, author := h.user("tl-r5"), h.user("tl-a5")
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	for i := 0; i < 5; i++ {
		h.timelineEntry(reader, author, old.Add(time.Duration(i)*time.Second))
	}
	fresh := h.timelineEntry(reader, author, time.Now().UTC())
	cutoff := pgtype.Timestamptz{Time: time.Now().UTC().Add(-90 * 24 * time.Hour), Valid: true}
	deleted, err := h.q.DeleteOldHubTimelineEntries(h.ctx, sqlc.DeleteOldHubTimelineEntriesParams{CountryShardID: shardtest.Number, Before: cutoff, Batch: 3})
	if err != nil || deleted != 3 {
		t.Fatalf("first batch deleted %d, %v", deleted, err)
	}
	// Other rows in a shared database may also be old, so count only ours.
	if n := h.timelineCount(reader); n < 3 {
		t.Fatalf("count = %d", n)
	}
	for i := 0; i < 5; i++ {
		if _, err := h.q.DeleteOldHubTimelineEntries(h.ctx, sqlc.DeleteOldHubTimelineEntriesParams{CountryShardID: shardtest.Number, Before: cutoff, Batch: 1000}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := h.q.ListHubTimelineEntries(h.ctx, sqlc.ListHubTimelineEntriesParams{ReaderHubUserDid: reader, PageLimit: 10})
	if err != nil || len(rows) != 1 || rows[0].PostID != fresh {
		t.Fatalf("remaining = %+v, %v", rows, err)
	}
}

func TestHubFollowLogOldRowDeletesStopAtTheLimit(t *testing.T) {
	h := newPostsHarness(t)
	user := h.user("tl-r6")
	for i := 0; i < 4; i++ {
		if _, err := h.tx.Exec(h.ctx,
			`INSERT INTO vetchium.hub_follow_log (hub_user_did, followed_at)
             VALUES ($1, now() - interval '2 days' - $2 * interval '1 second')`,
			user, i); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.q.InsertHubFollowLog(h.ctx, user); err != nil {
		t.Fatal(err)
	}
	cutoff := pgtype.Timestamptz{Time: time.Now().UTC().Add(-24 * time.Hour), Valid: true}
	if deleted, err := h.q.DeleteOldHubFollowLog(h.ctx, sqlc.DeleteOldHubFollowLogParams{CountryShardID: shardtest.Number, Before: cutoff, Batch: 2}); err != nil || deleted > 2 {
		t.Fatalf("first batch deleted %d, %v", deleted, err)
	}
	for i := 0; i < 5; i++ {
		if _, err := h.q.DeleteOldHubFollowLog(h.ctx, sqlc.DeleteOldHubFollowLogParams{CountryShardID: shardtest.Number, Before: cutoff, Batch: 1000}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := h.tx.QueryRow(h.ctx,
		`SELECT count(*) FROM vetchium.hub_follow_log WHERE hub_user_did = $1`, user).Scan(&n); err != nil || n != 1 {
		t.Fatalf("remaining = %d, %v", n, err)
	}
}

func TestHubPostFanOutQueues(t *testing.T) {
	h := newPostsHarness(t)
	author := h.user("tl-a7")
	h.setPlan(author, "hub-silver-tier")
	first, _ := h.create(author, "first")
	second, _ := h.create(author, "second")
	h.backdate(first, 2*time.Minute)
	h.backdate(second, time.Minute)

	mine := func() []sqlc.ListHubPostsToFanOutRow {
		rows, err := h.q.ListHubPostsToFanOut(h.ctx,
			sqlc.ListHubPostsToFanOutParams{CountryShardID: shardtest.Number, OldestLimit: 1000, NewestLimit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		var out []sqlc.ListHubPostsToFanOutRow
		for _, row := range rows {
			if row.AuthorHubUserDid == author {
				out = append(out, row)
			}
		}
		return out
	}
	rows := mine()
	if len(rows) != 2 || rows[0].PostID != first || rows[1].PostID != second ||
		rows[0].State != sqlc.VetchiumHubPostStateLive {
		t.Fatalf("pending = %+v", rows)
	}

	// The follower tenants are the distinct, sorted tenants of the
	// relationships with is_follower.
	if tenants := h.followerTenants(author); len(tenants) != 0 {
		t.Fatalf("tenants without followers = %v", tenants)
	}
	for i, tenant := range []string{"tenantc", "tenanta", "tenantc", "tenantb", "tenanta"} {
		follower := h.user(fmt.Sprintf("tl-f%d", i))
		h.ensureRelationship(author, follower, fmt.Sprintf("fol-%d", i))
		if _, err := h.tx.Exec(h.ctx, `UPDATE vetchium.hub_relationships
            SET is_follower = true, followed_at = now(), remote_tenant_id = $3
            WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
			author, follower, tenant); err != nil {
			t.Fatal(err)
		}
	}
	// A relationship that is not a follower names no tenant.
	other := h.user("tl-nf")
	h.ensureRelationship(author, other, "not-a-follower")
	if _, err := h.tx.Exec(h.ctx, `UPDATE vetchium.hub_relationships
        SET remote_tenant_id = 'tenantz'
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`, author, other); err != nil {
		t.Fatal(err)
	}
	if tenants := h.followerTenants(author); !slices.Equal(tenants,
		[]string{"tenanta", "tenantb", "tenantc"}) {
		t.Fatalf("tenants = %v", tenants)
	}

	if _, err := h.q.DeleteHubPostFanouts(h.ctx, []string{first}); err != nil {
		t.Fatal(err)
	}
	if rows := mine(); len(rows) != 1 || rows[0].PostID != second {
		t.Fatalf("after done = %+v", rows)
	}
}

func (h *postsHarness) followerTenants(author pgtype.UUID) []string {
	h.t.Helper()
	tenants, err := h.q.ListHubFollowerTenants(h.ctx, author)
	if err != nil {
		h.t.Fatal(err)
	}
	return tenants
}

// followCopy gives reader a copy that follows author in the given state.
func (h *postsHarness) followCopy(reader, author pgtype.UUID, state string) {
	h.t.Helper()
	if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.hub_relationship_copies (
            local_hub_user_did, remote_hub_user_did, remote_handle,
            remote_tenant_id, follow_state, followed_at)
        VALUES ($1, $2, 'author-handle', 'tenantb', $3::vetchium.hub_follow_state,
            CASE WHEN $3 IN ('pending', 'following') THEN now() END)
        ON CONFLICT (local_hub_user_did, remote_hub_user_did, country_shard_id)
        DO UPDATE
        SET follow_state = EXCLUDED.follow_state, followed_at = EXCLUDED.followed_at`,
		reader, author, state); err != nil {
		h.t.Fatal(err)
	}
}

// repeatEntry delivers the Repeat to reader, who follows repeater, and
// returns how many entries it inserted.
func (h *postsHarness) repeatEntry(reader, author, repeater pgtype.UUID, id string, at time.Time) int64 {
	h.t.Helper()
	h.followCopy(reader, repeater, "following")
	rows, err := h.q.InsertHubTimelineRepeatEntriesForReaders(h.ctx,
		sqlc.InsertHubTimelineRepeatEntriesForReadersParams{
			CountryShardID:   shardtest.Number,
			AuthorHubUserDid: author, AuthorHandle: "author-handle",
			AuthorTenantID: "tenant-b", PostID: id,
			EntryAt:            pgtype.Timestamptz{Time: at, Valid: true},
			RepeaterHubUserDid: repeater,
			RepeaterHandle:     pgtype.Text{String: "repeater", Valid: true},
			RepeaterTenantID:   pgtype.Text{String: "tenant-c", Valid: true},
		})
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func (h *postsHarness) entry(reader pgtype.UUID, id string) (repeater pgtype.UUID, at time.Time) {
	h.t.Helper()
	if err := h.tx.QueryRow(h.ctx, `SELECT repeater_hub_user_did, entry_at
        FROM vetchium.hub_timeline_entries
        WHERE reader_hub_user_did = $1 AND post_id = $2`, reader, id).Scan(&repeater, &at); err != nil {
		h.t.Fatal(err)
	}
	return repeater, at
}

func TestHubTimelineDirectEntryReplacesRepeatEntry(t *testing.T) {
	h := newPostsHarness(t)
	reader, author, repeater := h.user("tl-r8"), h.user("tl-a8"), h.user("tl-p8")
	id, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}
	repeatedAt := time.Now().UTC().Truncate(time.Microsecond)
	postedAt := repeatedAt.Add(-time.Hour)
	if rows := h.repeatEntry(reader, author, repeater, id, repeatedAt); rows != 1 {
		t.Fatalf("repeat entry rows = %d", rows)
	}
	if got, at := h.entry(reader, id); got != repeater || !at.Equal(repeatedAt) {
		t.Fatalf("repeat entry = %v %v", got, at)
	}
	// A direct insert replaces it: no repeater, entry_at the post's time.
	if rows := h.timelineEntryWithID(reader, author, id, postedAt); rows != 1 {
		t.Fatalf("direct insert rows = %d", rows)
	}
	if got, at := h.entry(reader, id); got.Valid || !at.Equal(postedAt) {
		t.Fatalf("direct entry = %v %v", got, at)
	}
	// A repeat insert over an existing entry changes nothing.
	if rows := h.repeatEntry(reader, author, repeater, id, repeatedAt); rows != 0 {
		t.Fatalf("repeat over direct rows = %d", rows)
	}
	if got, at := h.entry(reader, id); got.Valid || !at.Equal(postedAt) {
		t.Fatalf("entry after repeat = %v %v", got, at)
	}
	// So does a second repeat entry, and a repeat of a repeat entry.
	other := postidMust(t)
	h.repeatEntry(reader, author, repeater, other, repeatedAt)
	if rows := h.repeatEntry(reader, author, h.user("tl-p8b"), other, repeatedAt.Add(time.Minute)); rows != 0 {
		t.Fatalf("second repeat rows = %d", rows)
	}
	if got, at := h.entry(reader, other); got != repeater || !at.Equal(repeatedAt) {
		t.Fatalf("first repeat lost: %v %v", got, at)
	}
	// The backfill replaces a repeat entry too.
	rows, err := h.q.InsertHubTimelineEntries(h.ctx, sqlc.InsertHubTimelineEntriesParams{
		ReaderHubUserDid: reader, AuthorHubUserDid: author,
		AuthorHandle: "author-handle", AuthorTenantID: "tenant-b",
		PostIds:  []string{other},
		EntryAts: []pgtype.Timestamptz{{Time: postedAt, Valid: true}},
	})
	if err != nil || rows != 1 {
		t.Fatalf("backfill rows = %d, %v", rows, err)
	}
	if got, at := h.entry(reader, other); got.Valid || !at.Equal(postedAt) {
		t.Fatalf("backfilled entry = %v %v", got, at)
	}
}

func TestHubTimelineDirectEntryKeepsRepeatEntryOfAnotherAuthor(t *testing.T) {
	h := newPostsHarness(t)
	reader, author, stranger, repeater := h.user("tl-r10"), h.user("tl-a10"), h.user("tl-s10"), h.user("tl-p10")
	id := postidMust(t)
	repeatedAt := time.Now().UTC().Truncate(time.Microsecond)
	h.repeatEntry(reader, author, repeater, id, repeatedAt)
	// A direct entry that names another author does not replace the entry.
	if rows := h.timelineEntryWithID(reader, stranger, id, repeatedAt.Add(-time.Hour)); rows != 0 {
		t.Fatalf("direct insert of another author rows = %d", rows)
	}
	rows, err := h.q.InsertHubTimelineEntries(h.ctx, sqlc.InsertHubTimelineEntriesParams{
		ReaderHubUserDid: reader, AuthorHubUserDid: stranger,
		AuthorHandle: "author-handle", AuthorTenantID: "tenant-b",
		PostIds:  []string{id},
		EntryAts: []pgtype.Timestamptz{{Time: repeatedAt.Add(-time.Hour), Valid: true}},
	})
	if err != nil || rows != 0 {
		t.Fatalf("backfill of another author rows = %d, %v", rows, err)
	}
	if got, at := h.entry(reader, id); got != repeater || !at.Equal(repeatedAt) {
		t.Fatalf("repeat entry changed: %v %v", got, at)
	}
}

func postidMust(t *testing.T) string {
	t.Helper()
	id, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestHubTimelineDeleteByAuthorKeepsAThirdUsersRepeat(t *testing.T) {
	h := newPostsHarness(t)
	reader, a, b := h.user("tl-r9"), h.user("tl-a9"), h.user("tl-b9")
	now := time.Now().UTC()
	direct := h.timelineEntry(reader, a, now)
	// a repeated b's post; b repeated a's post (a third user's Repeat of a's
	// post stays when a goes).
	repeatedByA := postidMust(t)
	h.repeatEntry(reader, b, a, repeatedByA, now.Add(-time.Second))
	thirdUser := postidMust(t)
	h.repeatEntry(reader, a, b, thirdUser, now.Add(-2*time.Second))
	deleted, err := h.q.DeleteHubTimelineEntriesByAuthor(h.ctx, sqlc.DeleteHubTimelineEntriesByAuthorParams{
		ReaderHubUserDid: reader, AuthorHubUserDid: a})
	if err != nil || deleted != 2 {
		t.Fatalf("deleted %d, %v", deleted, err)
	}
	rows, err := h.q.ListHubTimelineEntries(h.ctx, sqlc.ListHubTimelineEntriesParams{
		ReaderHubUserDid: reader, PageLimit: 10})
	if err != nil || len(rows) != 1 || rows[0].PostID != thirdUser || rows[0].PostID == direct {
		t.Fatalf("remaining = %+v, %v", rows, err)
	}
	if !rows[0].RepeaterHubUserDid.Valid || rows[0].RepeaterHandle.String != "repeater" {
		t.Fatalf("repeater columns = %+v", rows[0])
	}
}

func TestHubTimelineOrdersAndTrimsByEntryAt(t *testing.T) {
	h := newPostsHarness(t)
	reader, author, repeater := h.user("tl-r10"), h.user("tl-a10"), h.user("tl-p10")
	base := time.Now().UTC().Add(-time.Hour)
	oldPost := postidMust(t)
	// An old post with a recent Repeat sorts by the Repeat's time.
	h.repeatEntry(reader, author, repeater, oldPost, base.Add(10*time.Minute))
	middle := h.timelineEntry(reader, author, base.Add(5*time.Minute))
	oldest := h.timelineEntry(reader, author, base)
	rows, err := h.q.ListHubTimelineEntries(h.ctx, sqlc.ListHubTimelineEntriesParams{
		ReaderHubUserDid: reader, PageLimit: 10})
	if err != nil || len(rows) != 3 || rows[0].PostID != oldPost || rows[1].PostID != middle || rows[2].PostID != oldest {
		t.Fatalf("order = %+v, %v", rows, err)
	}
	if deleted, err := h.q.DeleteHubTimelineEntriesBeyondNewest(h.ctx,
		sqlc.DeleteHubTimelineEntriesBeyondNewestParams{
			ReaderHubUserDid: reader, Keep: 2, Batch: 1000}); err != nil || deleted != 1 {
		t.Fatalf("trim deleted %d, %v", deleted, err)
	}
	if n := h.timelineCount(reader); n != 2 {
		t.Fatalf("count = %d", n)
	}
	rows, _ = h.q.ListHubTimelineEntries(h.ctx, sqlc.ListHubTimelineEntriesParams{
		ReaderHubUserDid: reader, PageLimit: 10})
	if len(rows) != 2 || rows[1].PostID != middle {
		t.Fatalf("after trim = %+v", rows)
	}
}

func (h *postsHarness) entriesForReaders(author pgtype.UUID, id string, at time.Time) int64 {
	h.t.Helper()
	rows, err := h.q.InsertHubTimelineEntriesForReaders(h.ctx,
		sqlc.InsertHubTimelineEntriesForReadersParams{
			CountryShardID:   shardtest.Number,
			AuthorHubUserDid: author, AuthorHandle: "author-handle",
			AuthorTenantID: "tenant-b", PostID: id,
			EntryAt: pgtype.Timestamptz{Time: at, Valid: true},
		})
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func TestHubTimelineEntriesForReadersFollowOnlyFollowingAndPending(t *testing.T) {
	h := newPostsHarness(t)
	author := h.user("tl-a11")
	readers := map[string]pgtype.UUID{}
	for _, state := range []string{"following", "pending", "none", "rejected"} {
		reader := h.user("tl-r11-" + state)
		h.followCopy(reader, author, state)
		readers[state] = reader
	}
	stranger := h.user("tl-r11-stranger")
	id := postidMust(t)
	postedAt := time.Now().UTC().Truncate(time.Microsecond)
	if rows := h.entriesForReaders(author, id, postedAt); rows != 2 {
		t.Fatalf("rows = %d, want 2", rows)
	}
	for state, reader := range readers {
		want := state == "following" || state == "pending"
		if got := h.timelineCount(reader) == 1; got != want {
			t.Errorf("%s reader has entry = %v, want %v", state, got, want)
		}
	}
	if h.timelineCount(stranger) != 0 {
		t.Error("a reader with no copy got an entry")
	}
	// A second delivery changes nothing.
	if rows := h.entriesForReaders(author, id, postedAt); rows != 0 {
		t.Fatalf("second delivery rows = %d", rows)
	}
}

func TestHubTimelineEntriesForReadersReplaceRepeatEntries(t *testing.T) {
	h := newPostsHarness(t)
	author, repeater, reader := h.user("tl-a12"), h.user("tl-p12"), h.user("tl-r12")
	h.followCopy(reader, author, "following")
	id := postidMust(t)
	repeatedAt := time.Now().UTC().Truncate(time.Microsecond)
	h.repeatEntry(reader, author, repeater, id, repeatedAt)
	postedAt := repeatedAt.Add(-time.Hour)
	if rows := h.entriesForReaders(author, id, postedAt); rows != 1 {
		t.Fatalf("rows = %d, want 1", rows)
	}
	if got, at := h.entry(reader, id); got.Valid || !at.Equal(postedAt) {
		t.Fatalf("direct entry = %v %v", got, at)
	}
}

func TestHubTimelineRepeatEntriesForReadersApplyRepeatRules(t *testing.T) {
	h := newPostsHarness(t)
	owner, repeater := h.user("tl-o13"), h.user("tl-p13")
	id := postidMust(t)
	repeatedAt := time.Now().UTC().Truncate(time.Microsecond)

	plain, pending := h.user("tl-r13-plain"), h.user("tl-r13-pending")
	muted, blocked := h.user("tl-r13-muted"), h.user("tl-r13-blocked")
	blockedByOwner, seen := h.user("tl-r13-by-owner"), h.user("tl-r13-seen")
	notFollowing := h.user("tl-r13-none")
	h.followCopy(plain, repeater, "following")
	h.followCopy(pending, repeater, "pending")
	h.followCopy(muted, repeater, "following")
	h.followCopy(blocked, repeater, "following")
	h.followCopy(blockedByOwner, repeater, "following")
	h.followCopy(seen, repeater, "following")
	h.followCopy(notFollowing, repeater, "none")
	h.followCopy(owner, repeater, "following")
	if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.hub_user_mutes (
            muter_hub_user_did, muted_hub_user_did, muted_handle, muted_tenant_id)
        VALUES ($1, $2, 'owner', 'tenantb')`, muted, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.hub_relationships (
            local_hub_user_did, remote_hub_user_did, remote_handle,
            remote_tenant_id, is_blocked, blocked_at)
        VALUES ($1, $2, 'owner', 'tenantb', true, now())`, blocked, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.hub_relationship_copies (
            local_hub_user_did, remote_hub_user_did, remote_handle,
            remote_tenant_id, blocked_by_remote)
        VALUES ($1, $2, 'owner', 'tenantb', true)`, blockedByOwner, owner); err != nil {
		t.Fatal(err)
	}
	// This reader already holds the original directly.
	h.timelineEntryWithID(seen, owner, id, repeatedAt.Add(-time.Hour))

	rows, err := h.q.InsertHubTimelineRepeatEntriesForReaders(h.ctx,
		sqlc.InsertHubTimelineRepeatEntriesForReadersParams{
			CountryShardID:     shardtest.Number,
			RepeaterHubUserDid: repeater, AuthorHubUserDid: owner,
			AuthorHandle: "owner", AuthorTenantID: "tenantb", PostID: id,
			EntryAt:          pgtype.Timestamptz{Time: repeatedAt, Valid: true},
			RepeaterHandle:   pgtype.Text{String: "repeater", Valid: true},
			RepeaterTenantID: pgtype.Text{String: "tenantc", Valid: true},
		})
	if err != nil || rows != 2 {
		t.Fatalf("rows = %d, %v; want 2", rows, err)
	}
	for name, reader := range map[string]pgtype.UUID{"plain": plain, "pending": pending} {
		if got, at := h.entry(reader, id); got != repeater || !at.Equal(repeatedAt) {
			t.Errorf("%s repeat entry = %v %v", name, got, at)
		}
	}
	for name, reader := range map[string]pgtype.UUID{
		"muted": muted, "blocked": blocked, "blocked by owner": blockedByOwner,
		"not following": notFollowing, "owner": owner,
	} {
		if h.timelineCount(reader) != 0 {
			t.Errorf("%s reader got an entry", name)
		}
	}
	if got, _ := h.entry(seen, id); got.Valid {
		t.Error("a repeat replaced a direct entry")
	}
}
