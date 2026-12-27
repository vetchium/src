// Package shardtest checks, in database tests, which country_shard the rows of
// a transaction carry (agent-guides/country-shards.md, CS-WRT-001).
package shardtest

import (
	"context"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	directoryspec "github.com/vetchium/src/typespec/directory"
)

// Name makes every row that config's connections insert without a
// transaction's own number default to number. Use it for the pool that seeds
// the accounts of a test.
func Name(config *pgxpool.Config, number int32) {
	config.ConnConfig.RuntimeParams["vetchium.country_shard_id"] =
		strconv.Itoa(int(number))
}

// RequireWritten finds the transaction that wrote the row xmin selects (a
// query of one xmin::text) and fails unless every row that transaction
// inserted or updated, in any table, has number, and each table of tables has
// one. A savepoint is a transaction of its own here: select a row that the code
// under test wrote, not one written outside its savepoint. Deleted rows are
// not seen.
func RequireWritten(
	t testing.TB, owner *pgxpool.Pool, number int32, tables []string,
	xmin string, args ...any,
) {
	t.Helper()
	ctx := context.Background()
	var transaction string
	if err := owner.QueryRow(ctx, xmin, args...).Scan(&transaction); err != nil {
		t.Fatalf("find the transaction: %v", err)
	}
	rows, err := owner.Query(ctx, `SELECT c.relname
        FROM pg_catalog.pg_class AS c
        JOIN pg_catalog.pg_attribute AS a ON a.attrelid = c.oid
        WHERE c.relnamespace = 'vetchium'::regnamespace
          AND c.relkind IN ('r', 'p') AND NOT c.relispartition
          AND a.attname = 'country_shard_id' AND NOT a.attisdropped
        ORDER BY c.relname`)
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var written []string
	for _, table := range all {
		found, err := owner.Query(ctx, `SELECT DISTINCT country_shard_id FROM `+
			pgx.Identifier{"vetchium", table}.Sanitize()+
			` WHERE xmin::text = $1`, transaction)
		if err != nil {
			t.Fatal(err)
		}
		numbers, err := pgx.CollectRows(found, pgx.RowTo[int32])
		if err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if len(numbers) == 0 {
			continue
		}
		written = append(written, table)
		if !slices.Equal(numbers, []int32{number}) {
			t.Errorf("%s has numbers %v, want %d", table, numbers, number)
		}
	}
	for _, table := range tables {
		if !slices.Contains(written, table) {
			t.Errorf("the transaction wrote %v, without %s", written, table)
		}
	}
}

// Keys is a shardkeys.Source that answers every number and purpose with one
// key, for a test that reads or writes the ciphertext itself.
type Keys [32]byte

func (k Keys) Subkey(context.Context, int32, string) ([32]byte, error) {
	return k, nil
}

func (k Keys) StoredSubkey(context.Context, int32, string) ([32]byte, error) {
	return k, nil
}

// Holders is a msgcheck.Table that maps each number to its tenant. It is its
// own newest copy.
type Holders map[directoryspec.CountryShardID]directoryspec.TenantID

func (h Holders) Refresh(context.Context) error { return nil }

func (h Holders) Tenant(
	number directoryspec.CountryShardID,
) (directoryspec.TenantID, bool) {
	tenant, known := h[number]
	return tenant, known
}

// Stale is a msgcheck.Table that answers from Old until it is loaded, then
// from Fresh. With Err the load fails and Old stays. Loads counts the loads.
type Stale struct {
	Old, Fresh Holders
	Err        error
	Loads      atomic.Int32
}

func (s *Stale) Tenant(
	number directoryspec.CountryShardID,
) (directoryspec.TenantID, bool) {
	if s.Loads.Load() > 0 && s.Err == nil {
		return s.Fresh.Tenant(number)
	}
	return s.Old.Tenant(number)
}

func (s *Stale) Refresh(context.Context) error {
	s.Loads.Add(1)
	return s.Err
}

// All is a msgcheck.Table that gives its tenant every number, for a test in
// which no number moves.
type All directoryspec.TenantID

func (All) Refresh(context.Context) error { return nil }

func (a All) Tenant(
	directoryspec.CountryShardID,
) (directoryspec.TenantID, bool) {
	return directoryspec.TenantID(a), true
}

// Number is the number that tests give their accounts. No column defaults to a
// number of its own, so a write that names none fails. It is one that a message
// can carry.
const Number int32 = 103

// Sender and Elsewhere are the numbers of accounts that send messages to a
// test's tenant: Sender in the tenant sgp, Elsewhere in deu.
const (
	Sender    int32 = 101
	Elsewhere int32 = 102
)

// Receiving is the table of a test whose accounts of number Number are at
// tenant and whose senders are Sender and Elsewhere.
func Receiving(tenant directoryspec.TenantID) Holders {
	return Holders{
		directoryspec.CountryShardID(Number):    tenant,
		directoryspec.CountryShardID(Sender):    "sgp",
		directoryspec.CountryShardID(Elsewhere): "deu",
	}
}

// OwnerPool is a pool of the schema owner, closed with t, whose rows default
// to Number.
func OwnerPool(t testing.TB, databaseURL string) *pgxpool.Pool {
	t.Helper()
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	Name(config, Number)
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
