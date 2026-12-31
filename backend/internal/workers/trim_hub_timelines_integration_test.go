package workers

import (
	"strings"
	"testing"
)

func (f *postsFixture) clearTrimAudit() {
	f.exec(`DELETE FROM vetchium.audit_events WHERE action = 'hub.timeline.trimmed'`)
}

// Old entries and follow log rows leave in commits of at most 1,000 rows of
// one table, each with its own audit event (PST-TL-008).
func TestTrimHubTimelinesDeletesOldRowsInBoundedCommitsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearTrimAudit()
	t.Cleanup(f.clearTrimAudit)
	reader, author := f.newUser(), f.newUser()
	insert := func(count int, age string) {
		f.exec(`INSERT INTO vetchium.hub_timeline_entries
            (reader_hub_user_did, author_hub_user_did, author_handle,
             author_country_shard_id, post_id, entry_at)
            SELECT $1, $2, 'author', 103,
                substr(md5(g::text || $3::text) || md5($3::text || g::text), 1, 40),
                now() - ($3::text)::interval + g * interval '1 millisecond'
            FROM generate_series(1, $4::int) AS g`, reader, author, age, count)
	}
	insert(1500, "100 days")
	insert(5, "10 days")
	f.exec(`INSERT INTO vetchium.hub_follow_log (hub_user_did, followed_at)
        SELECT $1, now() - interval '2 days' FROM generate_series(1, 1200)`, reader)
	f.exec(`INSERT INTO vetchium.hub_follow_log (hub_user_did) VALUES ($1)`, reader)

	if err := f.worker().trimHubTimelines(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_timeline_entries
        WHERE reader_hub_user_did = $1`, reader); got != "5" {
		t.Fatalf("entries left = %s, want 5", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_follow_log
        WHERE hub_user_did = $1`, reader); got != "1" {
		t.Fatalf("follow log rows left = %s, want 1", got)
	}
	if got := f.auditCounts("hub.timeline.trimmed", "hub_timeline_entries"); got != "[1000 500]" {
		t.Fatalf("entry audit counts = %s", got)
	}
	if got := f.auditCounts("hub.timeline.trimmed", "hub_follow_log"); got != "[1000 200]" {
		t.Fatalf("follow log audit counts = %s", got)
	}
}

// Trim keeps and removes entries by entry_at, so a repeat entry ages from the
// Repeat's time and not the original's (PST-TL-008).
func TestTrimHubTimelinesTrimsRepeatEntriesByEntryAtIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearTrimAudit()
	t.Cleanup(f.clearTrimAudit)
	reader, owner, repeater := f.newUser(), f.newUser(), f.newUser()
	insert := func(postID, age string) {
		f.exec(`INSERT INTO vetchium.hub_timeline_entries
            (reader_hub_user_did, author_hub_user_did, author_handle,
             author_country_shard_id, post_id, entry_at, repeater_hub_user_did,
             repeater_handle, repeater_country_shard_id)
            VALUES ($1, $2, 'owner', 103, $3, now() - $4::interval, $5,
                'repeater', 103)`, reader, owner, postID, age, repeater)
	}
	oldRepeat := strings.Repeat("a", 40)
	newRepeat := strings.Repeat("b", 40)
	insert(oldRepeat, "100 days")
	insert(newRepeat, "10 days")

	if err := f.worker().trimHubTimelines(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT string_agg(post_id, ',')
        FROM vetchium.hub_timeline_entries WHERE reader_hub_user_did = $1`, reader); got != newRepeat {
		t.Fatalf("entries left = %s, want %s", got, newRepeat)
	}
}

// A Timeline over 1,000 entries keeps its newest 1,000 by (entry_at, post_id),
// another reader's entries stay, and each commit deletes at most 1,000 rows
// and is audited (PST-TL-008).
func TestTrimHubTimelinesKeepsTheNewest1000OfEachReaderIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearTrimAudit()
	t.Cleanup(f.clearTrimAudit)
	big, small, huge, author := f.newUser(), f.newUser(), f.newUser(), f.newUser()
	insert := func(reader any, count int) {
		f.exec(`INSERT INTO vetchium.hub_timeline_entries
            (reader_hub_user_did, author_hub_user_did, author_handle,
             author_country_shard_id, post_id, entry_at)
            SELECT $1, $2, 'author', 103,
                substr(md5(g::text || $1::uuid::text) || md5($1::uuid::text || g::text), 1, 40),
                now() - interval '1 day' + g * interval '1 millisecond'
            FROM generate_series(1, $3::int) AS g`, reader, author, count)
	}
	insert(big, 1005)
	insert(small, 1000)
	insert(huge, 3500)
	newestOf := func(reader any) string {
		return f.scalar(`SELECT post_id FROM vetchium.hub_timeline_entries
            WHERE reader_hub_user_did = $1 ORDER BY entry_at DESC, post_id DESC
            LIMIT 1`, reader)
	}
	oldestOf := func(reader any) string {
		return f.scalar(`SELECT post_id FROM (
            SELECT post_id, entry_at FROM vetchium.hub_timeline_entries
            WHERE reader_hub_user_did = $1
            ORDER BY entry_at DESC, post_id DESC OFFSET 999 LIMIT 1) AS t`, reader)
	}
	bigNewest, bigKeptOldest := newestOf(big), oldestOf(big)

	// A page of one reader: the second over-limit reader is on the next page.
	worker := f.worker()
	worker.timelineReaderPage = 1
	if err := worker.trimHubTimelines(f.ctx); err != nil {
		t.Fatal(err)
	}
	count := func(reader any) string {
		return f.scalar(`SELECT count(*)::text FROM vetchium.hub_timeline_entries
            WHERE reader_hub_user_did = $1`, reader)
	}
	if got := count(big); got != "1000" {
		t.Fatalf("over-limit reader has %s entries, want 1000", got)
	}
	if got := count(small); got != "1000" {
		t.Fatalf("reader at the limit has %s entries, want 1000", got)
	}
	if got := count(huge); got != "1000" {
		t.Fatalf("huge reader has %s entries, want 1000", got)
	}
	if newestOf(big) != bigNewest || oldestOf(big) != bigKeptOldest {
		t.Fatal("the trim did not keep the newest 1,000")
	}
	got := f.auditCounts("hub.timeline.trimmed", "hub_timeline_entries")
	if got != "[5 1000 1000 500]" && got != "[1000 1000 500 5]" {
		t.Fatalf("audit counts = %s", got)
	}
}
