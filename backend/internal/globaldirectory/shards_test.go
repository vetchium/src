package globaldirectory

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/directoryclient/directorytest"
)

// seedShards replaces the country_shards table with the one the tests share.
// It removes every account too, because accounts refer to the table.
func seedShards(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx,
		`TRUNCATE vetchium.country_shards CASCADE`); err != nil {
		t.Fatal(err)
	}
	for _, shard := range directorytest.Shards().CountryShards {
		if _, err := pool.Exec(ctx, `
            INSERT INTO vetchium.country_shards (
                country_shard_id, data_country, tenant_id
            ) OVERRIDING SYSTEM VALUE VALUES ($1, $2, $3)`,
			shard.CountryShardID, shard.DataCountry, shard.TenantID,
		); err != nil {
			t.Fatal(err)
		}
	}
}
