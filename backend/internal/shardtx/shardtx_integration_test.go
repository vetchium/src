package shardtx

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// onePool holds one connection, so the next query shows what the last
// transaction left on it.
func onePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TENANT_DATABASE_URL")
	if url == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func current(t *testing.T, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) string {
	t.Helper()
	var number string
	if err := q.QueryRow(context.Background(), `SELECT COALESCE(
        current_setting('vetchium.country_shard_id', true), '')`,
	).Scan(&number); err != nil {
		t.Fatal(err)
	}
	return number
}

func TestRunNamesTheNumberForOneTransactionIntegration(t *testing.T) {
	pool := onePool(t)
	ctx := context.Background()
	if err := Run(ctx, pool, 7, func(tx pgx.Tx) error {
		if got := current(t, tx); got != "7" {
			t.Errorf("number in the transaction = %q, want 7", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := current(t, pool); got != "" {
		t.Errorf("number after the commit = %q, want none", got)
	}
}

func TestRunRollsBackWhenWorkFailsIntegration(t *testing.T) {
	pool := onePool(t)
	failure := errors.New("work failed")
	err := Run(context.Background(), pool, 7, func(pgx.Tx) error {
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("error = %v, want the work's", err)
	}
	if got := current(t, pool); got != "" {
		t.Errorf("number after the rollback = %q, want none", got)
	}
}

func TestFailedNamingLeavesNoTransactionIntegration(t *testing.T) {
	pool := onePool(t)
	ctx := context.Background()
	if _, err := begin(ctx, pool, "BEGIN; SELECT 1/0"); err == nil {
		t.Fatal("begin succeeded")
	}
	// A connection left in a failed transaction would refuse this.
	var idle bool
	if err := pool.QueryRow(ctx, `SELECT count(*) = 0 FROM pg_stat_activity
        WHERE datname = current_database() AND pid <> pg_backend_pid()
          AND query = 'BEGIN; SELECT 1/0'
          AND state LIKE 'idle in transaction%'`).Scan(&idle); err != nil {
		t.Fatal(err)
	}
	if !idle {
		t.Error("a transaction is still open")
	}
}
