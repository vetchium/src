package db

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/postid"
	"backend/internal/shardtest"
)

// The two tests here measure what the triggers of the migration add to a
// commit as vetchium_app. The control writes the same rows to a copy of
// hub_timeline_entries with the same keys and every trigger but the measured
// ones. They are opt-in because they are measurements, not checks:
//
//	VETCHIUM_BENCH=1 make test-go GOTESTFLAGS='-count=1 -run TriggerCost -v'
//
// VETCHIUM_BENCH_RUNS sets the runs per variant (default 100).

const (
	benchAuditTrigger = `CREATE CONSTRAINT TRIGGER audit_required
        AFTER INSERT OR UPDATE OR DELETE ON vetchium.bench_timeline_entries
        DEFERRABLE INITIALLY DEFERRED
        FOR EACH ROW EXECUTE FUNCTION vetchium.require_audit()`
	benchShardTrigger = `CREATE TRIGGER country_shard_insert
        BEFORE INSERT ON vetchium.bench_timeline_entries FOR EACH ROW
        WHEN (NEW.country_shard_id IS DISTINCT FROM
            vetchium.current_country_shard_id())
        EXECUTE FUNCTION vetchium.require_country_shard()`
)

// What the deferred audit_required constraint trigger adds to a fan-out
// commit: one post delivered to 1,000 readers plus one audit event.
func TestAuditTriggerCost(t *testing.T) {
	bench := newTriggerBench(t, 1000, benchShardTrigger)
	bench.compare(t, "audit", 1000)
}

// What the country_shard triggers add to an insert of 10,000 timeline rows and
// to a write of one row (CS-WRT-004).
func TestCountryShardTriggerCost(t *testing.T) {
	bench := newTriggerBench(t, 10000, benchAuditTrigger)
	bench.compare(t, "country_shard, 10,000 rows", 10000)
	bench.compare(t, "country_shard, 1 row", 1)
}

type triggerBench struct {
	owner, app *pgxpool.Pool
	readers    []string
	runs       int
}

// newTriggerBench creates the readers and the control table, which gets the
// triggers that the measurement does not remove.
func newTriggerBench(t *testing.T, readers int, kept string) *triggerBench {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	if os.Getenv("VETCHIUM_BENCH") != "1" {
		t.Skip("VETCHIUM_BENCH=1 is not set")
	}
	bench := &triggerBench{runs: 100}
	if v := os.Getenv("VETCHIUM_BENCH_RUNS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("VETCHIUM_BENCH_RUNS = %q", v)
		}
		bench.runs = n
	}
	ctx := context.Background()

	bench.owner = shardtest.OwnerPool(t, databaseURL)
	owner := bench.owner
	appURL, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	// The scratch databases give vetchium_app this password (db/scratch-postgres.sh).
	appURL.User = url.UserPassword("vetchium_app", "check-app-password")
	bench.app, err = pgxpool.New(ctx, appURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bench.app.Close)

	t.Cleanup(func() {
		bg := context.Background()
		_, _ = owner.Exec(bg, `DROP TABLE IF EXISTS vetchium.bench_timeline_entries`)
		_, _ = owner.Exec(bg, `DELETE FROM vetchium.hub_users WHERE handle LIKE 'audbench-%'`)
		_, _ = owner.Exec(bg, `DELETE FROM vetchium.audit_events WHERE action = 'bench.trigger-cost'`)
	})
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS vetchium.bench_timeline_entries`,
		`CREATE TABLE vetchium.bench_timeline_entries
            (LIKE vetchium.hub_timeline_entries INCLUDING ALL)`,
		// The same foreign key as the real table.
		`ALTER TABLE vetchium.bench_timeline_entries
            ADD FOREIGN KEY (reader_hub_user_did, country_shard_id)
            REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
            ON DELETE CASCADE`,
		`GRANT SELECT, INSERT ON vetchium.bench_timeline_entries TO vetchium_app`,
		kept,
	} {
		if _, err := owner.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := owner.Exec(ctx, `INSERT INTO vetchium.hub_users
        (hub_user_did, handle, email_address, email_digest, display_name,
         password_hash, resident_country, hub_plan_oid)
        SELECT uuidv7(), 'audbench-' || substr(md5(i::text), 1, 11),
               'audbench-' || i || '@example.com',
               sha256(convert_to('audbench-' || i || '@example.com', 'UTF8')),
               'Audit Bench', 'test-hash', 'SG', 'hub-free-tier'
        FROM generate_series(1, $1) AS i`, readers); err != nil {
		t.Fatal(err)
	}
	rows, err := owner.Query(ctx,
		`SELECT hub_user_did::text FROM vetchium.hub_users WHERE handle LIKE 'audbench-%'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var did string
		if err := rows.Scan(&did); err != nil {
			t.Fatal(err)
		}
		bench.readers = append(bench.readers, did)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(bench.readers) != readers {
		t.Fatalf("readers = %d", len(bench.readers))
	}
	return bench
}

// compare writes size timeline rows and one audit event, with the measured
// triggers (the real table) and without them (the control).
func (bench *triggerBench) compare(t *testing.T, name string, size int) {
	t.Helper()
	ctx := context.Background()
	type sample struct{ insert, commit, total time.Duration }
	measure := func(table string) sample {
		postID, err := postid.New()
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		tx, err := bench.app.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT vetchium.use_country_shard($1)`,
			shardtest.Number); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`INSERT INTO vetchium.%s
            (reader_hub_user_did, author_hub_user_did, author_handle,
             author_country_shard_id, post_id, entry_at)
            SELECT r, '00000000-0000-7000-8000-000000000001', 'author',
                   102, $2, now()
            FROM unnest($1::uuid[]) AS r`, table),
			bench.readers[:size], postID); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO vetchium.audit_events
            (tenant_id, action, entity_type, entity_id, actor_type, source)
            VALUES ('bench', 'bench.trigger-cost', 'post', $1, 'system', 'bench')`,
			postID); err != nil {
			t.Fatal(err)
		}
		inserted := time.Now()
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		end := time.Now()
		return sample{inserted.Sub(start), end.Sub(inserted), end.Sub(start)}
	}
	reset := func() {
		for _, table := range []string{"hub_timeline_entries", "bench_timeline_entries"} {
			if _, err := bench.owner.Exec(ctx, `DELETE FROM vetchium.`+table+
				` WHERE author_handle = 'author'`); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := bench.owner.Exec(ctx, `VACUUM vetchium.hub_timeline_entries, vetchium.bench_timeline_entries`); err != nil {
			t.Fatal(err)
		}
	}

	var with, without []sample
	// Warm-up: plans, caches, and the first connection.
	for range 5 {
		measure("hub_timeline_entries")
		measure("bench_timeline_entries")
	}
	reset()
	for i := range bench.runs {
		// Alternate which variant goes first so neither always sees the other's
		// bloat or checkpoint.
		if i%2 == 0 {
			with = append(with, measure("hub_timeline_entries"))
			without = append(without, measure("bench_timeline_entries"))
		} else {
			without = append(without, measure("bench_timeline_entries"))
			with = append(with, measure("hub_timeline_entries"))
		}
		if i%10 == 9 {
			reset()
		}
	}
	reset()

	var version string
	if err := bench.owner.QueryRow(ctx, `SHOW server_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: PostgreSQL %s, %d rows and 1 audit event per transaction, %d runs per variant, as vetchium_app",
		name, version, size, bench.runs)
	report := func(phase string, pick func(sample) time.Duration) {
		stat := func(samples []sample) (median, p95 time.Duration) {
			d := make([]time.Duration, len(samples))
			for i, s := range samples {
				d[i] = pick(s)
			}
			slices.Sort(d)
			return d[len(d)/2], d[(len(d)*95+99)/100-1]
		}
		wm, wp := stat(with)
		om, op := stat(without)
		t.Logf("%-7s triggers: median %8.2f ms  p95 %8.2f ms | without: median %8.2f ms  p95 %8.2f ms | median delta %+.2f ms (%+.1f%%)",
			phase, ms(wm), ms(wp), ms(om), ms(op), ms(wm-om), 100*float64(wm-om)/float64(om))
	}
	report("insert", func(s sample) time.Duration { return s.insert })
	report("commit", func(s sample) time.Duration { return s.commit })
	report("total", func(s sample) time.Duration { return s.total })
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
