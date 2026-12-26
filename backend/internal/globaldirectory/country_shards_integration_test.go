package globaldirectory

import (
	"context"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vetchium/src/typespec/common"

	"backend/internal/countrytable"
)

func newCountryShardTestService(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	pool := newHubEmailTestPool(t)
	reset := func() {
		if _, err := pool.Exec(context.Background(), `TRUNCATE
            vetchium.country_shards, vetchium.global_audit_events CASCADE`); err != nil {
			t.Fatal(err)
		}
	}
	reset()
	t.Cleanup(reset)
	return New(pool, testDigestKeyID), pool
}

func shardTable(countries ...countrytable.Country) *countrytable.Table {
	return &countrytable.Table{Countries: countries}
}

func country(code common.CountryCode, tenants ...string) countrytable.Country {
	return countrytable.Country{Country: code, Tenants: tenants}
}

func TestApplyCountryShardsAddsOnlyMissingPairs(t *testing.T) {
	service, pool := newCountryShardTestService(t)
	ctx := context.Background()
	table := shardTable(country("US", "usa1"), country("CA", "usa1", "sgp"))

	added, err := service.ApplyCountryShards(ctx, table)
	if err != nil || added != 3 {
		t.Fatalf("first apply added %d, %v", added, err)
	}
	first, err := service.ListCountryShards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var order []CountryShardPair
	for _, shard := range first.CountryShards {
		order = append(order, CountryShardPair{
			shard.DataCountry, string(shard.TenantID),
		})
		if shard.Version != 1 || shard.CountryShardID < 101 {
			t.Fatalf("new row %+v", shard)
		}
	}
	if want := tablePairs(table); !reflect.DeepEqual(order, want) {
		t.Fatalf("numbers follow %v, want file order %v", order, want)
	}

	added, err = service.ApplyCountryShards(ctx, table)
	if err != nil || added != 0 {
		t.Fatalf("second apply added %d, %v", added, err)
	}
	second, err := service.ListCountryShards(ctx)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("second apply changed %+v to %+v, %v", first, second, err)
	}

	var audited int
	if err := pool.QueryRow(ctx, `SELECT count(*)
        FROM vetchium.global_audit_events AS a
        INNER JOIN vetchium.country_shards AS c
            ON a.entity_id = c.country_shard_id::text
           AND a.actor_tenant_id = c.tenant_id
        WHERE a.action = 'global_directory.country_shard.added'
          AND a.payload->>'actor' = 'operator'`).Scan(&audited); err != nil {
		t.Fatal(err)
	}
	if audited != 3 {
		t.Fatalf("%d audit events name their row's tenant, want 3", audited)
	}
}

func TestCountryShardRowsArePermanent(t *testing.T) {
	service, pool := newCountryShardTestService(t)
	ctx := context.Background()
	if _, err := service.ApplyCountryShards(
		ctx, shardTable(country("IN", "ind1")),
	); err != nil {
		t.Fatal(err)
	}
	for name, statement := range map[string]string{
		"second row for a country in a tenant": `INSERT INTO vetchium.country_shards
            (data_country, tenant_id) VALUES ('IN', 'ind1')`,
		"delete":         `DELETE FROM vetchium.country_shards`,
		"country change": `UPDATE vetchium.country_shards SET data_country = 'NP'`,
		"tenant change without a new version": `UPDATE vetchium.country_shards
            SET tenant_id = 'sgp'`,
		"new version without a tenant change": `UPDATE vetchium.country_shards
            SET version = version + 1`,
		"chosen number": `INSERT INTO vetchium.country_shards
            (country_shard_id, data_country, tenant_id) VALUES (7, 'NP', 'ind1')`,
	} {
		if _, err := pool.Exec(ctx, statement); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE vetchium.country_shards
        SET tenant_id = 'sgp', version = version + 1`); err != nil {
		t.Fatalf("move to another tenant: %v", err)
	}
}

func TestCountryShardNumbersAreNotReusedAfterRollback(t *testing.T) {
	service, pool := newCountryShardTestService(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rolledBack int32
	if err := tx.QueryRow(ctx, `INSERT INTO vetchium.country_shards
        (data_country, tenant_id) VALUES ('IN', 'ind1')
        RETURNING country_shard_id`).Scan(&rolledBack); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyCountryShards(
		ctx, shardTable(country("IN", "ind1")),
	); err != nil {
		t.Fatal(err)
	}
	list, err := service.ListCountryShards(ctx)
	if err != nil || len(list.CountryShards) != 1 ||
		int32(list.CountryShards[0].CountryShardID) <= rolledBack {
		t.Fatalf("after rolling back %d: %+v, %v", rolledBack, list, err)
	}
}

func TestCheckCountryShardsReportsMissingAndExtraPairs(t *testing.T) {
	service, _ := newCountryShardTestService(t)
	ctx := context.Background()
	applied := shardTable(country("US", "usa1"), country("CA", "usa1"))
	if _, err := service.ApplyCountryShards(ctx, applied); err != nil {
		t.Fatal(err)
	}
	diff, err := service.CheckCountryShards(ctx, applied)
	if err != nil || len(diff.Missing)+len(diff.Extra) != 0 {
		t.Fatalf("matching table: %+v, %v", diff, err)
	}
	diff, err = service.CheckCountryShards(ctx,
		shardTable(country("US", "usa1"), country("CA", "sgp")))
	want := CountryShardDiff{
		Missing: []CountryShardPair{{"CA", "sgp"}},
		Extra:   []CountryShardPair{{"CA", "usa1"}},
	}
	if err != nil || !reflect.DeepEqual(diff, want) {
		t.Fatalf("diff %+v, %v; want %+v", diff, err, want)
	}
}
