package workers

import (
	"strings"
	"testing"
	"time"

	"backend/internal/appconfig"
)

const retentionTestMarker = "retention-test"

func (f *postsFixture) retentionWorker() *Worker {
	w := f.worker()
	w.retentionDB = f.app
	w.retention = appconfig.Retention{
		AuditEvents: 8760 * time.Hour, FederationHistory: 8760 * time.Hour,
	}
	return w
}

func (f *postsFixture) clearRetentionAudit() {
	f.exec(`DELETE FROM vetchium.audit_events
        WHERE action IN ('federation.history.pruned',
                         'database.partition.dropped')`)
}

// Each table's old rows leave in commits of at most 1,000 rows with one audit
// event each, and rows inside the retention stay (D8).
func TestPruneFederationHistoryDeletesOldRowsInBoundedCommitsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearRetentionAudit()
	t.Cleanup(f.clearRetentionAudit)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_inbox WHERE kind = $1`, retentionTestMarker)
		f.exec(`DELETE FROM vetchium.federation_event_watermarks WHERE kind = $1`, retentionTestMarker)
		f.exec(`DELETE FROM vetchium.federation_shard_event_watermarks WHERE kind = $1`, retentionTestMarker)
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE kind = $1`, retentionTestMarker)
		f.exec(`DELETE FROM vetchium.federation_operations WHERE kind = $1`, retentionTestMarker)
	})
	user := f.newUser()

	f.exec(`INSERT INTO vetchium.federation_inbox
        (event_id, source_country_shard_id, kind, aggregate_type, aggregate_id,
         aggregate_version, payload_digest, applied, received_at)
        SELECT gen_random_uuid(), 101, $1, 'x', 'x', 1, sha256('x'), true,
            CASE WHEN g <= 1500 THEN now() - interval '400 days'
                 ELSE now() - interval '10 days' END
        FROM generate_series(1, 1503) AS g`, retentionTestMarker)

	f.exec(`INSERT INTO vetchium.federation_event_watermarks
        (kind, destination_principal_did, origin_principal_did,
         aggregate_type, aggregate_id, aggregate_version, updated_at)
        SELECT $1, $2, $2, 'x', g::text, 1,
            CASE WHEN g <= 1200 THEN now() - interval '400 days' ELSE now() END
        FROM generate_series(1, 1202) AS g`, retentionTestMarker, user)
	f.exec(`INSERT INTO vetchium.federation_shard_event_watermarks
        (kind, origin_principal_did, aggregate_type, aggregate_id,
         aggregate_version, updated_at)
        SELECT $1, $2, 'x', g::text, 1,
            CASE WHEN g <= 1100 THEN now() - interval '400 days' ELSE now() END
        FROM generate_series(1, 1101) AS g`, retentionTestMarker, user)

	// Pending rows are due far in the future so the stack's own deliverer
	// leaves them alone.
	outbox := func(count int, created, failed string, leased bool) {
		f.exec(`INSERT INTO vetchium.federation_outbox
            (event_id, kind, destination_principal_type, destination_principal_did,
             aggregate_type, aggregate_id, aggregate_version, payload_bytes,
             created_at, failed_at, next_attempt_at, lease_token, leased_until)
            SELECT gen_random_uuid(), $1, 'hub_user', $2, 'x', 'x', 1, '\x7b7d',
                now() - ($3::text)::interval,
                CASE WHEN $4::text = '' THEN NULL ELSE now() - ($4::text)::interval END,
                now() + interval '30 days',
                CASE WHEN $5::boolean THEN gen_random_uuid() END,
                CASE WHEN $5::boolean THEN now() + interval '1 hour' END
            FROM generate_series(1, $6::int)`,
			retentionTestMarker, user, created, failed, leased, count)
	}
	outbox(1100, "500 days", "400 days", false) // failed long ago
	outbox(1, "500 days", "", false)            // stalled, no lease
	outbox(1, "500 days", "", true)             // stalled, leased: stays
	outbox(1, "20 days", "5 days", false)       // failed recently: stays
	outbox(1, "2 days", "", false)              // pending: stays

	operation := func(count int, state, expiresIn string) {
		f.exec(`INSERT INTO vetchium.federation_operations
            (operation_id, command_id, kind, target_authority, aggregate_id,
             owner_principal_type, owner_principal_id, idempotency_key,
             request_digest, payload_bytes, state, response_status,
             response_ciphertext, completed_at, created_at, updated_at,
             expires_at, authority_principal_type, authority_principal_did)
            SELECT gen_random_uuid(), gen_random_uuid(), $1, 'tenant', 'x',
                'system', 'x', g::text || $2::text || $3::text, sha256('x'), '\x7b7d',
                ($2::text)::vetchium.federation_operation_state,
                CASE WHEN $2::text = 'pending' THEN NULL ELSE 200 END,
                CASE WHEN $2::text = 'pending' THEN NULL ELSE '\x00'::bytea END,
                CASE WHEN $2::text = 'pending' THEN NULL ELSE now() - interval '40 days' END,
                now() - interval '50 days', now() - interval '50 days',
                now() + ($3::text)::interval, 'hub_user', $4
            FROM generate_series(1, $5::int) AS g`,
			retentionTestMarker, state, expiresIn, user, count)
	}
	operation(1100, "succeeded", "-30 days")
	operation(1, "pending", "-30 days")  // unresolved: stays
	operation(1, "succeeded", "30 days") // replay window open: stays

	if err := f.retentionWorker().pruneFederationHistory(f.ctx); err != nil {
		t.Fatal(err)
	}

	left := func(table, where string) string {
		return f.scalar(`SELECT count(*)::text FROM vetchium.` + table +
			` WHERE ` + where)
	}
	for table, want := range map[string]string{
		"federation_inbox":                  "3",
		"federation_event_watermarks":       "2",
		"federation_shard_event_watermarks": "1",
		"federation_outbox":                 "3",
		"federation_operations":             "2",
	} {
		if got := left(table, "kind = '"+retentionTestMarker+"'"); got != want {
			t.Errorf("%s rows left = %s, want %s", table, got, want)
		}
	}
	for table, want := range map[string]string{
		"federation_inbox":                  "[1000 500]",
		"federation_event_watermarks":       "[1000 200]",
		"federation_shard_event_watermarks": "[1000 100]",
		"federation_outbox":                 "[1000 101]",
		"federation_operations":             "[1000 100]",
	} {
		if got := f.auditCounts("federation.history.pruned", table); got != want {
			t.Errorf("%s audit counts = %s, want %s", table, got, want)
		}
	}
}

// A partition whose whole range ended before the retention is dropped with
// one audit event, in either table; the current month's and the default
// partition stay (D8).
func TestDropExpiredPartitionsDropsOldPartitionsAndAuditsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearRetentionAudit()
	t.Cleanup(f.clearRetentionAudit)
	t.Cleanup(func() {
		f.exec(`DROP TABLE IF EXISTS vetchium.audit_events_2019_03`)
		f.exec(`DROP TABLE IF EXISTS vetchium.federation_outbox_history_2019_03`)
	})
	f.exec(`CREATE TABLE vetchium.audit_events_2019_03
        PARTITION OF vetchium.audit_events
        FOR VALUES FROM ('2019-03-01 00:00:00+00') TO ('2019-04-01 00:00:00+00')`)
	f.exec(`CREATE TABLE vetchium.federation_outbox_history_2019_03
        PARTITION OF vetchium.federation_outbox_history
        FOR VALUES FROM ('2019-03-01 00:00:00+00') TO ('2019-04-01 00:00:00+00')`)
	f.exec(`INSERT INTO vetchium.audit_events
        (tenant_id, action, entity_type, entity_id, actor_type, source, created_at)
        VALUES ('sgp', 'old.event', 'x', 'x', 'x', 'x', '2019-03-15 00:00:00+00')`)

	if err := f.retentionWorker().dropExpiredPartitions(f.ctx); err != nil {
		t.Fatal(err)
	}

	exists := func(name string) bool {
		return f.scalar(`SELECT (to_regclass('vetchium.`+name+`') IS NOT NULL)::text`) == "true"
	}
	if exists("audit_events_2019_03") || exists("federation_outbox_history_2019_03") {
		t.Fatal("an expired partition was kept")
	}
	current := time.Now().UTC().Format("2006_01")
	for _, name := range []string{
		"audit_events_" + current, "audit_events_default",
		"federation_outbox_history_" + current,
	} {
		if !exists(name) {
			t.Errorf("%s was dropped", name)
		}
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.audit_events
        WHERE action = 'old.event'`); got != "0" {
		t.Fatalf("old audit rows left = %s, want 0", got)
	}
	for _, partition := range []string{
		"audit_events_2019_03", "federation_outbox_history_2019_03",
	} {
		if got := f.scalar(`SELECT count(*)::text FROM vetchium.audit_events
            WHERE action = 'database.partition.dropped' AND entity_id = $1
              AND tenant_id = 'sgp'
              AND payload ->> 'partition' = $1
              AND (payload ->> 'range_start')::timestamptz = '2019-03-01 00:00:00+00'
              AND (payload ->> 'range_end')::timestamptz = '2019-04-01 00:00:00+00'`,
			partition); got != "1" {
			t.Errorf("%s drop audit events = %s, want 1", partition, got)
		}
	}
}

// A partition inside the retention stays, and the function serves only the
// allowlisted tables and never a cutoff in the future (D8).
func TestDropExpiredPartitionsKeepsRecentPartitionsAndEnforcesAllowlistIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearRetentionAudit()
	t.Cleanup(f.clearRetentionAudit)
	t.Cleanup(func() { f.exec(`DROP TABLE IF EXISTS vetchium.audit_events_2019_03`) })
	f.exec(`CREATE TABLE vetchium.audit_events_2019_03
        PARTITION OF vetchium.audit_events
        FOR VALUES FROM ('2019-03-01 00:00:00+00') TO ('2019-04-01 00:00:00+00')`)

	// The partition's range ends before 2019-04-01 but a cutoff inside the
	// month does not reach it.
	var dropped int
	if err := f.app.QueryRow(f.ctx, `SELECT vetchium.drop_expired_partitions(
        'vetchium.audit_events', '2019-03-20 00:00:00+00', 'sgp')`).Scan(&dropped); err != nil ||
		dropped != 0 {
		t.Fatalf("dropped = %d, err = %v, want 0", dropped, err)
	}
	if f.scalar(`SELECT (to_regclass('vetchium.audit_events_2019_03') IS NOT NULL)::text`) != "true" {
		t.Fatal("a partition inside the retention was dropped")
	}

	for name, sql := range map[string]string{
		"a table outside the allowlist": `SELECT vetchium.drop_expired_partitions(
            'vetchium.hub_users', now(), 'sgp')`,
		"a cutoff in the future": `SELECT vetchium.drop_expired_partitions(
            'vetchium.audit_events', now() + interval '1 day', 'sgp')`,
		"a malformed tenant": `SELECT vetchium.drop_expired_partitions(
            'vetchium.audit_events', now() - interval '365 days', 'SGP 1')`,
		"a cutoff inside the 90-day floor": `SELECT vetchium.drop_expired_partitions(
            'vetchium.audit_events', now() - interval '89 days', 'sgp')`,
	} {
		_, err := f.app.Exec(f.ctx, sql)
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	_, err := f.app.Exec(f.ctx, `SELECT vetchium.drop_expired_partitions(
        'vetchium.audit_events', now() - interval '89 days', 'sgp')`)
	if err == nil || !strings.Contains(err.Error(), "at least 90 days") {
		t.Fatalf("floor error = %v", err)
	}
	_, err = f.app.Exec(f.ctx, `SELECT vetchium.drop_expired_partitions(
        'vetchium.hub_users', now(), 'sgp')`)
	if err == nil || !strings.Contains(err.Error(), "is not partitioned by month") {
		t.Fatalf("allowlist error = %v", err)
	}
	// Partitions the function made carry the parent's append-only grants.
	current := time.Now().UTC().Format("2006_01")
	if _, err := f.app.Exec(f.ctx,
		`DELETE FROM vetchium.audit_events_`+current+` WHERE false`); err == nil {
		t.Fatal("the application role deleted audit rows of a partition")
	}
	if _, err := f.app.Exec(f.ctx, `DROP TABLE vetchium.audit_events_`+current); err == nil {
		t.Fatal("the application role ran DDL")
	}
}
