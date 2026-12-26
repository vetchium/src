package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// shardConn is one owner connection whose work is rolled back or removed by
// the test.
func shardConn(t *testing.T) *pgx.Conn {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	conn, err := pgx.Connect(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func insertShardHubUser(
	ctx context.Context, q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}, label string,
) (did string, shard int32, err error) {
	err = q.QueryRow(ctx, `INSERT INTO vetchium.hub_users (
            hub_user_did, handle, email_address, email_digest, display_name,
            password_hash, resident_country, hub_plan_oid
        ) VALUES (uuidv7(), $1, $1::text || '@shard.test',
            sha256(convert_to($1::text, 'UTF8')),
            'Shard User', 'x', 'IN', 'hub-free-tier')
        RETURNING hub_user_did::text, country_shard_id`,
		label).Scan(&did, &shard)
	return did, shard, err
}

// The number lasts as long as its transaction. The setting that stays on the
// pooled connection is empty, not NULL (CS-WRT-001).
func TestCountryShardNumberEndsWithItsTransaction(t *testing.T) {
	conn := shardConn(t)
	ctx := context.Background()
	label := fmt.Sprintf("s%06d", os.Getpid()%1000000)
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), `DELETE FROM vetchium.hub_users
            WHERE handle LIKE $1 || '%'`, label)
	})

	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT vetchium.use_country_shard(101)`); err != nil {
		t.Fatal(err)
	}
	_, shard, err := insertShardHubUser(ctx, tx, label+"a-0123456789a")
	if err != nil || shard != 101 {
		t.Fatalf("named insert = %d, %v", shard, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, err = insertShardHubUser(ctx, conn, label+"b-0123456789a")
	var failure *pgconn.PgError
	if !errors.As(err, &failure) || failure.Code != "23502" {
		t.Fatalf("unnamed insert: error = %v, want a not-null violation", err)
	}
}

// A child row always has the number of its parent (CS-TBL-001), and 0 is not
// a number of an account (CS-TBL-002).
func TestChildRowCannotHaveAnotherCountryShard(t *testing.T) {
	conn := shardConn(t)
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`SELECT vetchium.use_country_shard(101)`); err != nil {
		t.Fatal(err)
	}
	did, _, err := insertShardHubUser(ctx, tx, "shardkid-0123456789a")
	if err != nil {
		t.Fatal(err)
	}
	refused := func(name, code string, shard int) {
		t.Helper()
		nested, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = nested.Rollback(ctx) }()
		_, err = nested.Exec(ctx, `INSERT INTO vetchium.hub_websites (
                hub_user_did, website_url, country_shard_id
            ) VALUES ($1, 'https://shard.test', $2)`, did, shard)
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("%s: error = %v, want SQLSTATE %s", name, err, code)
		}
	}
	refused("another number", "23503", 2)
	refused("zero", "23514", 0)
}

// A SET NULL key names the column that it clears, so it never clears the
// number, and an Org child row has the number of its parent (CS-TBL-001).
func TestOrgRowsKeepTheCountryShardOfTheirParent(t *testing.T) {
	conn := shardConn(t)
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var org, manager, creator, opening, stage, applicant, application string
	if err := tx.QueryRow(ctx, `SELECT uuidv7()::text, uuidv7()::text,
        uuidv7()::text, uuidv7()::text, uuidv7()::text, uuidv7()::text,
        uuidv7()::text`).Scan(&org, &manager, &creator, &opening, &stage,
		&applicant, &application); err != nil {
		t.Fatal(err)
	}
	exec(`SELECT vetchium.use_country_shard(101)`)
	exec(`INSERT INTO vetchium.orgs (
            org_did, display_name, country, default_language, org_plan_oid
        ) VALUES ($1, 'Shard Org', 'IN', 'en-US', 'org-free-tier')`, org)
	for user, email := range map[string]string{
		manager: "manager@shard.test", creator: "creator@shard.test",
	} {
		exec(`INSERT INTO vetchium.org_users (
                org_user_id, org_did, email_address, preferred_language
            ) VALUES ($1, $2, $3, 'en-US')`, user, org, email)
	}
	exec(`INSERT INTO vetchium.org_openings (
            org_opening_id, org_did, opening_number, hiring_manager_id,
            created_by
        ) VALUES ($1, $2, 1, $3, $4)`, opening, org, manager, creator)
	exec(`INSERT INTO vetchium.org_opening_stages (
            org_opening_stage_id, org_opening_id, position, name, stage_kind
        ) VALUES ($1, $2, 1, 'Screen', 'review')`, stage, opening)
	exec(`INSERT INTO vetchium.org_applicants (
            org_applicant_id, org_did, applicant_kind, hub_user_did
        ) VALUES ($1, $2, 'hub_user', uuidv7())`, applicant, org)
	exec(`INSERT INTO vetchium.org_applications (
            org_application_id, org_opening_id, application_number,
            org_applicant_id, application_state, snapshot, current_stage_id
        ) VALUES ($1, $2, 1, $3, 'not_progressing', '{"display_name": "A"}', $4)`,
		application, opening, applicant, stage)

	nested, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = nested.Exec(ctx, `INSERT INTO vetchium.org_users (
            org_user_id, org_did, email_address, preferred_language,
            country_shard_id
        ) VALUES (uuidv7(), $1, 'other@shard.test', 'en-US', 102)`, org)
	var failure *pgconn.PgError
	if !errors.As(err, &failure) || failure.Code != "23503" {
		t.Fatalf("another number: error = %v", err)
	}
	if err := nested.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	exec(`DELETE FROM vetchium.org_users WHERE org_user_id = $1`, manager)
	exec(`DELETE FROM vetchium.org_opening_stages
        WHERE org_opening_stage_id = $1`, stage)
	var cleared bool
	var openingShard, applicationShard int32
	if err := tx.QueryRow(ctx, `SELECT o.hiring_manager_id IS NULL
                AND a.current_stage_id IS NULL,
            o.country_shard_id, a.country_shard_id
        FROM vetchium.org_openings AS o
        JOIN vetchium.org_applications AS a USING (org_opening_id)
        WHERE o.org_opening_id = $1`, opening).Scan(
		&cleared, &openingShard, &applicationShard); err != nil {
		t.Fatal(err)
	}
	if !cleared || openingShard != 101 || applicationShard != 101 {
		t.Fatalf("cleared %v, numbers %d and %d",
			cleared, openingShard, applicationShard)
	}
}

// Only the two ledgers hold rows that belong to no account (CS-TBL-002).
func TestOnlyTheTwoLedgersAcceptZero(t *testing.T) {
	conn := shardConn(t)
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`SELECT vetchium.use_country_shard(0)`); err != nil {
		t.Fatal(err)
	}
	for _, accepted := range []string{
		`INSERT INTO vetchium.audit_events (
            tenant_id, action, entity_type, entity_id, actor_type, source
        ) VALUES ('check', 'check', 'check', 'check', 'check', 'check')`,
		`INSERT INTO vetchium.idempotency_ledger (
            operation, binding_id, idempotency_key, request_digest, expires_at
        ) VALUES ('check', 'check', 'check', sha256('check'),
            now() + interval '1 hour')`,
	} {
		if _, err := tx.Exec(ctx, accepted); err != nil {
			t.Fatalf("ledger row with 0: %v", err)
		}
	}
	nested, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nested.Rollback(ctx) }()
	_, err = nested.Exec(ctx, `INSERT INTO vetchium.hub_user_count_deltas (
            hub_user_did, follower_delta
        ) VALUES (uuidv7(), 1)`)
	var failure *pgconn.PgError
	if !errors.As(err, &failure) || failure.Code != "23514" {
		t.Fatalf("delta with 0: error = %v, want a check violation", err)
	}
}

// ensure_monthly_partitions builds a partition with LIKE, which must carry the
// column, the key, and the check of the parent (CS-TBL-001).
func TestNewPartitionsHaveTheCountryShard(t *testing.T) {
	conn := shardConn(t)
	ctx := context.Background()
	for _, parent := range []string{
		"audit_events", "federation_outbox_history",
	} {
		t.Run(parent, func(t *testing.T) {
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			var created int
			if err := tx.QueryRow(ctx, `SELECT vetchium.ensure_monthly_partitions(
                    ('vetchium.' || $1)::regclass, 12)`,
				parent).Scan(&created); err != nil {
				t.Fatal(err)
			}
			if created == 0 {
				t.Fatal("no partition was missing")
			}
			var bad int
			if err := tx.QueryRow(ctx, `SELECT count(*)
                FROM pg_inherits AS i
                WHERE i.inhparent = ('vetchium.' || $1)::regclass
                  AND NOT (
                    EXISTS (SELECT 1 FROM pg_constraint AS k
                        JOIN pg_attribute AS a ON a.attrelid = k.conrelid
                            AND a.attnum = k.conkey[cardinality(k.conkey)]
                        WHERE k.conrelid = i.inhrelid AND k.contype = 'p'
                          AND a.attname = 'country_shard_id')
                    AND EXISTS (SELECT 1 FROM pg_constraint AS k
                        WHERE k.conrelid = i.inhrelid AND k.contype = 'c'
                          AND pg_get_constraintdef(k.oid)
                              LIKE '%country_shard_id >%')
                  )`, parent).Scan(&bad); err != nil {
				t.Fatal(err)
			}
			if bad != 0 {
				t.Fatalf("%d partitions lack the key or the check", bad)
			}
		})
	}
}
