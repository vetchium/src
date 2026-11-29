package workers

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

// The reaper removes the other region's handle and routing hint once a pair
// has been idle 30 days (PST-REL-015). It keeps every row that still holds a
// follow, a pending follow, or a block, and the version counter of a row that
// ever held a block.
func TestReapHubRelationshipsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	owner := f.newUser()
	remotes := map[string]pgtype.UUID{}
	for _, name := range []string{
		"idle", "follower", "blocked", "recent", "unblocked", "unblocked-again",
		"none-copy", "rejected-copy", "pending-copy", "following-copy",
		"blocked-by-remote-copy", "recent-copy",
	} {
		remotes[name] = f.newUser()
	}
	relationship := func(name string, follower, blocked bool, version int, age string) {
		handle := "remote-handle"
		if name == "unblocked-again" {
			handle = "" // scrubbed by an earlier run
		}
		f.exec(`INSERT INTO vetchium.hub_relationships
            (local_hub_user_did, remote_hub_user_did, remote_handle,
             remote_tenant_id, is_follower, followed_at, is_blocked, blocked_at,
             version, updated_at)
            VALUES ($1, $2, $7, 'sgp', $3,
                CASE WHEN $3 THEN now() END, $4, CASE WHEN $4 THEN now() END,
                $5, now() - $6::interval)`,
			owner, remotes[name], follower, blocked, version, age, handle)
	}
	relationship("idle", false, false, 1, "31 days")
	relationship("follower", true, false, 1, "31 days")
	relationship("blocked", false, true, 2, "31 days")
	relationship("recent", false, false, 1, "29 days")
	relationship("unblocked", false, false, 3, "31 days")
	relationship("unblocked-again", false, false, 3, "31 days")

	copyRow := func(name, state string, blockedByRemote bool, age string) {
		f.exec(`INSERT INTO vetchium.hub_relationship_copies
            (local_hub_user_did, remote_hub_user_did, remote_handle,
             remote_tenant_id, follow_state, follow_seq, followed_at,
             blocked_by_remote, updated_at)
            VALUES ($1, $2, 'remote-handle', 'sgp',
                $3::text::vetchium.hub_follow_state, 3,
                CASE WHEN $3 IN ('pending', 'following') THEN now() END,
                $4, now() - $5::interval)`,
			owner, remotes[name], state, blockedByRemote, age)
	}
	copyRow("none-copy", "none", false, "31 days")
	copyRow("rejected-copy", "rejected", false, "31 days")
	copyRow("pending-copy", "pending", false, "31 days")
	copyRow("following-copy", "following", false, "31 days")
	copyRow("blocked-by-remote-copy", "rejected", true, "31 days")
	copyRow("recent-copy", "none", false, "29 days")

	state := func(table, name string) string {
		return f.scalar(`SELECT COALESCE((SELECT remote_handle || ':' ||
                CASE WHEN $1 = 'hub_relationships' THEN version::text ELSE '-' END
            FROM (
                SELECT remote_hub_user_did, remote_handle, version
                FROM vetchium.hub_relationships WHERE $1 = 'hub_relationships'
                    AND local_hub_user_did = $2
                UNION ALL
                SELECT remote_hub_user_did, remote_handle, 0
                FROM vetchium.hub_relationship_copies
                WHERE $1 = 'hub_relationship_copies' AND local_hub_user_did = $2
            ) AS r WHERE r.remote_hub_user_did = $3), 'gone')`,
			table, owner, remotes[name])
	}
	run := func() {
		if err := f.worker().reapHubRelationships(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	run()
	for name, want := range map[string]string{
		"idle":            "gone",
		"follower":        "remote-handle:1",
		"blocked":         "remote-handle:2",
		"recent":          "remote-handle:1",
		"unblocked":       ":3",
		"unblocked-again": ":3",
	} {
		if got := state("hub_relationships", name); got != want {
			t.Errorf("relationship %s = %q, want %q", name, got, want)
		}
	}
	for name, want := range map[string]string{
		"none-copy":              "gone",
		"rejected-copy":          "gone",
		"pending-copy":           "remote-handle:-",
		"following-copy":         "remote-handle:-",
		"blocked-by-remote-copy": "remote-handle:-",
		"recent-copy":            "remote-handle:-",
	} {
		if got := state("hub_relationship_copies", name); got != want {
			t.Errorf("copy %s = %q, want %q", name, got, want)
		}
	}
	if got := f.scalar(`SELECT remote_tenant_id FROM vetchium.hub_relationships
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		owner, remotes["unblocked"]); got != "" {
		t.Errorf("scrubbed row keeps the routing hint %q", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.audit_events
        WHERE action = 'hub.relationship.reaped' AND payload ->> 'count' IS NOT NULL`); got == "0" {
		t.Error("the reaper wrote no audit events")
	}

	// A second run changes nothing: the scrubbed row is not scrubbed again.
	before := f.scalar(`SELECT count(*)::text FROM vetchium.audit_events
        WHERE action = 'hub.relationship.reaped'`)
	run()
	if after := f.scalar(`SELECT count(*)::text FROM vetchium.audit_events
        WHERE action = 'hub.relationship.reaped'`); after != before {
		t.Errorf("audit events %s -> %s after a second run", before, after)
	}
	f.exec(`DELETE FROM vetchium.audit_events WHERE action = 'hub.relationship.reaped'`)
}
