package db

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// shardAppConn is a connection that logs in as vetchium_app, as every service
// does. SET ROLE would not do: a foreign key cascade runs as the table owner,
// and only the login then shows that the application started it.
func shardAppConn(t *testing.T) *pgx.Conn {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	appURL, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	// The scratch databases give vetchium_app this password
	// (db/scratch-postgres.sh).
	appURL.User = url.UserPassword("vetchium_app", "check-app-password")
	conn, err := pgx.Connect(context.Background(), appURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func guardTx(t *testing.T, conn *pgx.Conn, statements ...string) pgx.Tx {
	t.Helper()
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	return tx
}

// refuses runs work in a savepoint of tx and requires the refusal of a
// country_shard guard.
func refuses(t *testing.T, tx pgx.Tx, name string, work func(pgx.Tx) error) {
	t.Helper()
	ctx := context.Background()
	nested, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nested.Rollback(ctx) }()
	err = work(nested)
	var failure *pgconn.PgError
	if !errors.As(err, &failure) || failure.Code != "23000" {
		t.Errorf("%s: error = %v, want SQLSTATE 23000", name, err)
	}
}

func statement(sql string, args ...any) func(pgx.Tx) error {
	return func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), sql, args...)
		return err
	}
}

const (
	guardAuditEvent = `INSERT INTO vetchium.audit_events (
            tenant_id, action, entity_type, entity_id, actor_type, source,
            country_shard_id
        ) VALUES ('check', 'check.guard', 'check', 'check', 'check', 'check', $1)`
	guardDelta = `INSERT INTO vetchium.hub_user_count_deltas (
            hub_user_did, follower_delta, country_shard_id
        ) VALUES (uuidv7(), 1, $1)`
)

// A transaction names one country_shard, whoever opens it (CS-WRT-004).
func TestATransactionNamesOneCountryShard(t *testing.T) {
	for name, conn := range map[string]*pgx.Conn{
		"owner": shardConn(t), "application": shardAppConn(t),
	} {
		t.Run(name, func(t *testing.T) {
			tx := guardTx(t, conn,
				`SELECT vetchium.use_country_shard(101)`,
				`SELECT vetchium.use_country_shard(101)`)
			for _, second := range []string{"102", "0"} {
				refuses(t, tx, "then "+second, statement(
					`SELECT vetchium.use_country_shard(`+second+`)`))
			}
		})
	}
}

func TestTheApplicationWritesOnlyRowsOfTheNamedCountryShard(t *testing.T) {
	ctx := context.Background()
	owner, app := shardConn(t), shardAppConn(t)
	if _, err := owner.Exec(ctx, `INSERT INTO vetchium.hub_user_count_deltas (
            hub_user_did, follower_delta, country_shard_id
        ) VALUES ('00000000-0000-7000-8000-0000000000a1', 1, 102)`); err != nil {
		t.Fatalf("the owner without a number: %v", err)
	}
	t.Cleanup(func() {
		_, _ = owner.Exec(context.Background(),
			`DELETE FROM vetchium.hub_user_count_deltas
            WHERE hub_user_did = '00000000-0000-7000-8000-0000000000a1'`)
	})
	const other = `hub_user_did = '00000000-0000-7000-8000-0000000000a1'`

	tx := guardTx(t, app, `SELECT vetchium.use_country_shard(101)`)
	if _, err := tx.Exec(ctx, guardDelta, 101); err != nil {
		t.Fatalf("a row of the named number: %v", err)
	}
	// An admin's idempotency record and an account's audit event share a
	// transaction (CS-WRT-003).
	if _, err := tx.Exec(ctx, guardAuditEvent, 0); err != nil {
		t.Fatalf("an audit event with 0: %v", err)
	}
	if _, err := tx.Exec(ctx, guardAuditEvent, 101); err != nil {
		t.Fatalf("an audit event of the account: %v", err)
	}
	refuses(t, tx, "insert", statement(guardDelta, 102))
	refuses(t, tx, "audit event of another number",
		statement(guardAuditEvent, 102))
	refuses(t, tx, "update of another number", statement(
		`UPDATE vetchium.hub_user_count_deltas SET follower_delta = 2
        WHERE `+other))
	refuses(t, tx, "delete of another number", statement(
		`DELETE FROM vetchium.hub_user_count_deltas WHERE `+other))
	refuses(t, tx, "change of the number", statement(
		`UPDATE vetchium.hub_user_count_deltas SET country_shard_id = 102
        WHERE country_shard_id = 101`))
	refuses(t, tx, "copy", func(tx pgx.Tx) error {
		_, err := tx.CopyFrom(ctx,
			pgx.Identifier{"vetchium", "hub_user_count_deltas"},
			[]string{"hub_user_did", "follower_delta", "country_shard_id"},
			pgx.CopyFromRows([][]any{
				{"00000000-0000-7000-8000-0000000000a2", int32(1), int32(102)},
			}))
		return err
	})

	unnamed := guardTx(t, shardAppConn(t))
	refuses(t, unnamed, "insert without a number", statement(guardDelta, 101))
	refuses(t, unnamed, "update without a number", statement(
		`UPDATE vetchium.hub_user_count_deltas SET follower_delta = 2
        WHERE `+other))
}

// A ledger row with 0 never gets the number of an account, and the reverse
// (CS-TBL-002).
func TestALedgerRowKeepsItsCountryShard(t *testing.T) {
	ctx := context.Background()
	tx := guardTx(t, shardAppConn(t), `SELECT vetchium.use_country_shard(101)`)
	for _, number := range []int{0, 101} {
		if _, err := tx.Exec(ctx, `INSERT INTO vetchium.idempotency_ledger (
                operation, binding_id, idempotency_key, request_digest,
                expires_at, country_shard_id
            ) VALUES ('check', 'check', $1, sha256('check'),
                now() + interval '1 hour', $2)`,
			strconv.Itoa(number), number); err != nil {
			t.Fatal(err)
		}
	}
	refuses(t, tx, "0 to the named number", statement(
		`UPDATE vetchium.idempotency_ledger SET country_shard_id = 101
        WHERE operation = 'check' AND country_shard_id = 0`))
	refuses(t, tx, "the named number to 0", statement(
		`UPDATE vetchium.idempotency_ledger SET country_shard_id = 0
        WHERE operation = 'check' AND country_shard_id = 101`))
}

// The owner (migrations, seeds, fixtures) is exempt, and replication runs no
// origin trigger. A test that acts as the application with SET ROLE is not.
func TestCountryShardGuardExemptions(t *testing.T) {
	ctx := context.Background()
	conn := shardConn(t)
	tx := guardTx(t, conn, `SELECT vetchium.use_country_shard(101)`)
	if _, err := tx.Exec(ctx, guardDelta, 102); err != nil {
		t.Fatalf("the owner: %v", err)
	}
	if _, err := tx.Exec(ctx, `SET LOCAL ROLE vetchium_app`); err != nil {
		t.Fatal(err)
	}
	refuses(t, tx, "after SET ROLE", statement(guardDelta, 102))
	for _, setting := range []string{
		`RESET ROLE`, `SET LOCAL session_replication_role = replica`,
		`SET LOCAL ROLE vetchium_app`,
	} {
		if _, err := tx.Exec(ctx, setting); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(ctx, guardDelta, 102); err != nil {
		t.Fatalf("a replication session: %v", err)
	}
}

func TestDeletingAnAccountAndAPostPassesTheGuard(t *testing.T) {
	ctx := context.Background()
	owner, app := shardConn(t), shardAppConn(t)
	tx := guardTx(t, owner, `SELECT vetchium.use_country_shard(101)`)
	did, _, err := insertShardHubUser(ctx, tx, "guardbye-0123456789a")
	if err != nil {
		t.Fatal(err)
	}
	const post = "00000000000000000000guardpost00000000000"
	const kept = "00000000000000000000guardkept00000000000"
	for _, id := range []string{post, kept} {
		for _, sql := range []string{
			`INSERT INTO vetchium.hub_posts (
                post_id, author_hub_user_did, kind, body
            ) VALUES ($1, $2, 'post', 'x')`,
			`INSERT INTO vetchium.hub_post_revisions (post_id, revision, body)
            SELECT $1, 1, 'x' WHERE $2::uuid IS NOT NULL`,
			`INSERT INTO vetchium.hub_post_counters (post_id)
            SELECT $1 WHERE $2::uuid IS NOT NULL`,
		} {
			if _, err := tx.Exec(ctx, sql, id, did); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO vetchium.hub_websites (
            hub_user_did, website_url
        ) VALUES ($1, 'https://guard.test')`, did); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = owner.Exec(ctx,
			`DELETE FROM vetchium.hub_users WHERE hub_user_did = $1`, did)
		_, _ = owner.Exec(ctx,
			`DELETE FROM vetchium.audit_events WHERE action = 'check.guard'`)
	})

	wrong := guardTx(t, shardAppConn(t), `SELECT vetchium.use_country_shard(102)`)
	refuses(t, wrong, "delete of another number's account", statement(
		`DELETE FROM vetchium.hub_users WHERE hub_user_did = $1`, did))

	gone := guardTx(t, app, `SELECT vetchium.use_country_shard(101)`)
	for _, sql := range []string{
		`DELETE FROM vetchium.hub_posts WHERE post_id = '` + post + `'`,
		`DELETE FROM vetchium.hub_users WHERE handle = 'guardbye-0123456789a'`,
	} {
		if _, err := gone.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := gone.Exec(ctx, guardAuditEvent, 101); err != nil {
		t.Fatal(err)
	}
	if err := gone.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := owner.QueryRow(ctx, `SELECT count(*)
        FROM vetchium.hub_post_revisions WHERE post_id IN ($1, $2)`,
		post, kept).Scan(&left); err != nil || left != 0 {
		t.Fatalf("revisions left = %d, %v", left, err)
	}
}

// A cascade runs as the table owner, and the guard still checks its rows. The
// parent here has no guard of its own, so only the child's can refuse.
func TestCountryShardGuardChecksCascadedRows(t *testing.T) {
	ctx := context.Background()
	owner := shardConn(t)
	drop := func() {
		_, _ = owner.Exec(context.Background(), `DROP TABLE IF EXISTS
            vetchium.guard_child, vetchium.guard_parent`)
	}
	drop()
	t.Cleanup(drop)
	for _, sql := range []string{
		`CREATE TABLE vetchium.guard_parent (id integer PRIMARY KEY)`,
		`CREATE TABLE vetchium.guard_child (
            id integer REFERENCES vetchium.guard_parent ON DELETE CASCADE,
            country_shard_id integer NOT NULL)`,
		`CREATE TRIGGER country_shard_delete
        BEFORE DELETE ON vetchium.guard_child FOR EACH ROW
        WHEN (OLD.country_shard_id IS DISTINCT FROM
            vetchium.current_country_shard_id())
        EXECUTE FUNCTION vetchium.require_country_shard()`,
		`INSERT INTO vetchium.guard_parent VALUES (1)`,
		`INSERT INTO vetchium.guard_child VALUES (1, 102)`,
	} {
		if _, err := owner.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	tx := guardTx(t, shardAppConn(t), `SELECT vetchium.use_country_shard(101)`)
	refuses(t, tx, "cascade",
		statement(`DELETE FROM vetchium.guard_parent WHERE id = 1`))
}

// A partition made after the migration takes its parent's triggers.
func TestCountryShardGuardCoversNewPartitions(t *testing.T) {
	ctx := context.Background()
	tx := guardTx(t, shardAppConn(t), `SELECT vetchium.use_country_shard(101)`)
	var created int
	if err := tx.QueryRow(ctx, `SELECT vetchium.ensure_monthly_partitions(
            'vetchium.audit_events', 12)`).Scan(&created); err != nil {
		t.Fatal(err)
	}
	if created == 0 {
		t.Fatal("no partition was missing")
	}
	// Ten months ahead is in a partition that the call just made.
	later := time.Now().UTC().AddDate(0, 10, 0)
	partition := "vetchium.audit_events_" + later.Format("2006_01")
	for name, table := range map[string]string{
		"through the parent": "vetchium.audit_events",
		"into the partition": partition,
	} {
		refuses(t, tx, name, statement(`INSERT INTO `+table+` (
                tenant_id, action, entity_type, entity_id, actor_type, source,
                created_at, country_shard_id
            ) VALUES ('check', 'check', 'check', 'check', 'check', 'check',
                $1, 102)`, later))
	}
}
