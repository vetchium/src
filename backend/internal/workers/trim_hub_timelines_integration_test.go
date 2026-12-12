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
             author_tenant_id, post_id, entry_at)
            SELECT $1, $2, 'author', 'sgp',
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
             author_tenant_id, post_id, entry_at, repeater_hub_user_did,
             repeater_handle, repeater_tenant_id)
            VALUES ($1, $2, 'owner', 'sgp', $3, now() - $4::interval, $5,
                'repeater', 'sgp')`, reader, owner, postID, age, repeater)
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
