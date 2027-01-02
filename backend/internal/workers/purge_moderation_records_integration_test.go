package workers

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/dbvalue"
	"backend/internal/moderation/moderationtest"
	"backend/internal/shardtest"
)

// The purge removes closed cases that are past the retention and keeps open
// ones, ones whose content is still hidden, and suspended accounts
// (MOD-RET-001).
func TestPurgeModerationRecordsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	seed := moderationtest.New(t, f.owner, shardtest.Number)
	author := seed.HubUser()
	org := seed.Org("active")
	seed.Opening(org, 1, "published", true)
	seed.Opening(org, 2, "published", false)

	post := seed.Post(author, "post", "hidden")
	article := seed.Post(author, "article", "hidden")
	removed := seed.Post(author, "post", "removed")
	reply := seed.Reply(author, post, "hidden")
	removedReply := seed.Reply(author, post, "hidden")
	f.exec(`UPDATE vetchium.hub_reply_texts
        SET state = 'removed', body = NULL, removed_at = now()
        WHERE reply_id = $1`, removedReply)
	newID := func() pgtype.UUID {
		t.Helper()
		id, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	const old, recent = "400 days", "300 days"
	cases := []struct {
		name, target, key string
		owner             pgtype.UUID
		status, age       string
		open, kept        bool
	}{
		{"old closed", "post", "a", author, "visible", old, false, false},
		{"old deleted", "post", "b", author, "deleted", old, false, false},
		{"old open", "post", "c", author, "visible", old, true, true},
		{"recent", "post", "d", author, "visible", recent, false, true},
		{"suspended user", "hub_user", "e", author, "suspended", old, false, true},
		{"suspended Org", "org", "f", org.DID, "suspended", old, false, true},
		{"hidden post", "post", post, author, "hidden", old, false, true},
		{"hidden Article", "article", article, author, "hidden", old, false, true},
		{"hidden post its author removed", "post", removed, author, "hidden", old, false, false},
		{"hidden post that is gone", "post", "gone", author, "hidden", old, false, false},
		{"hidden reply", "reply", reply, author, "hidden", old, false, true},
		{"hidden reply removed", "reply", removedReply, author, "hidden", old, false, false},
		{"hidden Opening", "opening", dbvalue.FormatUUID(org.DID) + ":1", org.DID, "hidden", old, false, true},
		{"Opening not hidden", "opening", dbvalue.FormatUUID(org.DID) + ":2", org.DID, "hidden", old, false, false},
		{"Opening gone", "opening", dbvalue.FormatUUID(org.DID) + ":3", org.DID, "hidden", old, false, false},
		{"recent hidden gone", "post", "gone-recently", author, "hidden", recent, false, true},
	}
	ids := make([]pgtype.UUID, len(cases))
	for i, test := range cases {
		ids[i] = newID()
		reports, state := 0, "closed"
		if test.open {
			reports, state = 1, "open"
		}
		decision := newID()
		f.exec(`INSERT INTO vetchium.moderation_cases (case_id, target_type,
                target_key, owner_did, status, state, open_reports,
                total_reports, current_decision_id, last_activity_at)
            VALUES ($1, $2, $3, $4, $5, $6, $7, $7, $8,
                now() - $9::interval)`,
			ids[i], test.target, test.key, test.owner, test.status, state,
			reports, decision, test.age)
		f.exec(`INSERT INTO vetchium.moderation_decisions (decision_id,
                case_id, action, decided_by_admin_user_id, decided_by_email)
            VALUES ($1, $2, 'dismiss_reports', $1, 'admin@example.com')`,
			decision, ids[i])
	}
	oldReport, newReport := newID(), newID()
	f.exec(`INSERT INTO vetchium.hub_sent_reports (sent_report_id,
            hub_user_did, created_at)
        VALUES ($1, $3, now() - interval '25 hours'),
               ($2, $3, now() - interval '23 hours')`,
		oldReport, newReport, author)
	clearAudit := func() {
		f.exec(`DELETE FROM vetchium.audit_events
            WHERE action = 'moderation.records.purged'`)
	}
	clearAudit()
	t.Cleanup(clearAudit)

	w := f.retentionWorker()
	w.retention.ModerationRecords = 8760 * time.Hour
	// A second run finds nothing more to do.
	for range 2 {
		if err := w.purgeModerationRecords(f.ctx); err != nil {
			t.Fatal(err)
		}
	}

	for i, test := range cases {
		kept := f.scalar(`SELECT (count(*) = 1)::text
            FROM vetchium.moderation_cases WHERE case_id = $1`, ids[i])
		decisions := f.scalar(`SELECT (count(*) = 1)::text
            FROM vetchium.moderation_decisions WHERE case_id = $1`, ids[i])
		want := "false"
		if test.kept {
			want = "true"
		}
		if kept != want || decisions != want {
			t.Errorf("%s: case %s, decision %s, want %s",
				test.name, kept, decisions, want)
		}
	}
	if got := f.scalar(`SELECT string_agg(sent_report_id::text, ',')
        FROM vetchium.hub_sent_reports WHERE hub_user_did = $1`,
		author); got != dbvalue.FormatUUID(newReport) {
		t.Errorf("sent reports left = %s", got)
	}
	if got := f.scalar(`SELECT string_agg(entity_id, ',' ORDER BY entity_id)
        FROM vetchium.audit_events
        WHERE action = 'moderation.records.purged'`); got !=
		"hub_sent_reports,moderation_cases" {
		t.Errorf("audit events = %s", got)
	}
	if got := f.scalar(`SELECT payload->>'retention_seconds'
        FROM vetchium.audit_events
        WHERE action = 'moderation.records.purged'
          AND entity_id = 'hub_sent_reports'`); got != "86400" {
		t.Errorf("audited retention of sent reports = %s", got)
	}
}
