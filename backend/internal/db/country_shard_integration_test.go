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
	// TEMPORARY(T18): without the fallback this is a not-null violation.
	_, shard, err = insertShardHubUser(ctx, conn, label+"b-0123456789a")
	if err != nil || shard != 1 {
		t.Fatalf("unnamed insert = %d, %v", shard, err)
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
