package workers

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func monthsAhead(count int) string {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month()+time.Month(count), 1, 0, 0, 0, 0,
		time.UTC).Format("2006_01")
}

// The function builds each partition standalone and attaches it with the
// application role's rights revoked and the parent's indexes, and a second
// call creates nothing.
func TestEnsureMonthlyPartitionsAttachesRevokedIndexedPartitionsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	for _, parent := range []string{"audit_events", "federation_outbox_history"} {
		name := "vetchium." + parent + "_" + monthsAhead(3)
		f.exec(`DROP TABLE IF EXISTS ` + name)

		var created int
		if err := f.app.QueryRow(f.ctx, `SELECT vetchium.ensure_monthly_partitions(
            'vetchium.`+parent+`', 3)`).Scan(&created); err != nil || created != 1 {
			t.Fatalf("%s created = %d, err = %v, want 1", parent, created, err)
		}
		if got := f.scalar(`SELECT count(*)::text FROM pg_inherits
            WHERE inhparent = 'vetchium.` + parent + `'::regclass
              AND inhrelid = '` + name + `'::regclass`); got != "1" {
			t.Errorf("%s is not attached to its parent", name)
		}
		for privilege, want := range map[string]string{
			"SELECT": "true", "INSERT": "true",
			"UPDATE": "false", "DELETE": "false", "TRUNCATE": "false",
		} {
			if got := f.scalar(`SELECT has_table_privilege('vetchium_app', '` +
				name + `', '` + privilege + `')::text`); got != want {
				t.Errorf("%s %s privilege = %s, want %s", name, privilege, got, want)
			}
		}
		if got := f.scalar(`SELECT ((
            SELECT count(*) FROM pg_index WHERE indrelid = '` + name + `'::regclass
        ) = (
            SELECT count(*) FROM pg_index WHERE indrelid = 'vetchium.` + parent + `'::regclass
        ))::text`); got != "true" {
			t.Errorf("%s lacks an index of its parent", name)
		}
		if err := f.app.QueryRow(f.ctx, `SELECT vetchium.ensure_monthly_partitions(
            'vetchium.`+parent+`', 3)`).Scan(&created); err != nil || created != 0 {
			t.Fatalf("%s repeat created = %d, err = %v, want 0", parent, created, err)
		}
	}
	if got := f.scalar(`SELECT (to_regclass('vetchium.federation_outbox_history_default')
        IS NOT NULL)::text`); got != "true" {
		t.Error("the outbox history has no default partition")
	}
	if got := f.scalar(`SELECT has_table_privilege('vetchium_app',
        'vetchium.federation_outbox_history_default', 'DELETE')::text`); got != "false" {
		t.Error("the application role may delete from the history default partition")
	}
}

// A parent held by another transaction makes the job fail within about a
// second instead of queueing every writer behind it.
func TestEnsureMonthlyPartitionsGivesUpOnABusyParentIntegration(t *testing.T) {
	f := newPostsFixture(t)
	const parent = "vetchium.federation_outbox_history"
	f.exec(`DROP TABLE IF EXISTS ` + parent + `_` + monthsAhead(3))
	t.Cleanup(func() {
		f.exec(`SELECT vetchium.ensure_monthly_partitions('` + parent + `', 3)`)
	})

	holder, err := f.owner.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(f.ctx) }()
	if _, err := holder.Exec(f.ctx,
		`LOCK TABLE `+parent+` IN SHARE UPDATE EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	_, err = f.app.Exec(f.ctx, `SELECT vetchium.ensure_monthly_partitions('`+parent+`', 3)`)
	elapsed := time.Since(started)
	if err == nil || !strings.Contains(err.Error(), "lock timeout") {
		t.Fatalf("err = %v, want a lock timeout", err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("gave up after %s, want about 1s", elapsed)
	}
	if err := holder.Rollback(f.ctx); err != nil && err != pgx.ErrTxClosed {
		t.Fatal(err)
	}
}
