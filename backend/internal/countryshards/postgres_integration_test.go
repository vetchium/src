package countryshards_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/countryshards"
	"backend/internal/shardtx"
)

func tenantPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestCopySurvivesARestartWithoutTheDirectoryIntegration(t *testing.T) {
	pool := tenantPool(t)
	const id = countryshards.ID(900001)
	remove := func() {
		for _, sql := range []string{
			`DELETE FROM vetchium.account_country_shards WHERE country_shard_id = 900001`,
			`DELETE FROM vetchium.country_shards WHERE country_shard_id = 900001`,
		} {
			if _, err := pool.Exec(context.Background(), sql); err != nil {
				t.Fatal(err)
			}
		}
	}
	remove()
	t.Cleanup(remove)

	store := countryshards.NewStore(pool, "sgp", "countryshards-test")
	before := countryshards.NewTable(&source{
		shards: []directoryspec.CountryShard{shard(id, "usa1", 1)},
	}, store, "sgp")
	audits := func() (count int) {
		if err := pool.QueryRow(t.Context(), `SELECT count(*)
			FROM vetchium.audit_events
			WHERE action = 'country_shards.refreshed'
			  AND actor_id = 'countryshards-test'
			  AND payload->'country_shard_ids' @> '[900001]'`,
		).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	first := audits()
	for range 2 {
		if err := before.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := audits() - first; got != 1 {
		t.Fatalf("audit events for one change = %d", got)
	}

	did := newDID(t)
	accounts := countryshards.NewAccounts(pool)
	if err := accounts.Remember(t.Context(), directoryspec.PrincipalHubUser,
		did, id); err != nil {
		t.Fatal(err)
	}

	after := countryshards.NewTable(
		&source{err: errors.New("directory down")}, store, "sgp",
	)
	if err := after.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	expectTenant(t, after, id, "usa1")
	stored, known, err := countryshards.NewAccounts(pool).Number(
		t.Context(), directoryspec.PrincipalHubUser, did)
	if err != nil || !known || stored != id {
		t.Fatalf("stored number = %d, %t, %v", stored, known, err)
	}
	if _, known, err := accounts.Number(
		t.Context(), directoryspec.PrincipalOrg, did); err != nil || known {
		t.Fatalf("an Org lookup found a Hub user: %t, %v", known, err)
	}
}

// A local account needs no directory answer: its own row has the number.
func TestNumberReadsLocalAccountsIntegration(t *testing.T) {
	pool := tenantPool(t)
	did := newDID(t)
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(),
			`DELETE FROM vetchium.orgs WHERE org_did = $1`, did); err != nil {
			t.Error(err)
		}
	})
	insert := func(number int32, sql string) {
		t.Helper()
		if err := shardtx.Run(t.Context(), pool, number,
			func(tx pgx.Tx) error {
				_, err := tx.Exec(t.Context(), sql, did)
				return err
			}); err != nil {
			t.Fatal(err)
		}
	}
	insert(900002, `INSERT INTO vetchium.orgs (
            org_did, display_name, country, default_language, org_plan_oid,
            org_state
        ) VALUES ($1, 'Local Org', 'SG', 'en-US', 'org-free-tier',
            'provisioning')`)
	accounts := countryshards.NewAccounts(pool)
	number := func() (countryshards.ID, bool) {
		t.Helper()
		id, known, err := accounts.Number(
			t.Context(), directoryspec.PrincipalOrg, did)
		if err != nil {
			t.Fatal(err)
		}
		return id, known
	}
	if id, known := number(); known {
		t.Fatalf("a provisioning Org has number %d", id)
	}
	insert(900002, `UPDATE vetchium.orgs SET org_state = 'active'
        WHERE org_did = $1`)
	if id, known := number(); !known || id != 900002 {
		t.Fatalf("local Org number = %d, %t", id, known)
	}
}

func newDID(t *testing.T) string {
	t.Helper()
	var random [6]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	return "01999999-0000-7000-8000-" + hex.EncodeToString(random[:])
}
