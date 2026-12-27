package commandtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vetchium/src/typespec/common"

	"backend/internal/dbvalue"
	"backend/internal/shardtest"
)

// OwnerIn is a pool of the schema owner whose rows default to number.
func OwnerIn(t *testing.T, number int32) *pgxpool.Pool {
	t.Helper()
	config, err := pgxpool.ParseConfig(os.Getenv("TENANT_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	shardtest.Name(config, number)
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// NewID returns a fresh principal or entity id.
func NewID(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Key is a fresh idempotency key and the digest of its request.
func Key(t *testing.T) (common.IdempotencyKey, []byte) {
	t.Helper()
	key := "command-family-" + dbvalue.FormatUUID(NewID(t))
	digest := sha256.Sum256([]byte(key))
	return common.IdempotencyKey(key), digest[:]
}

// SeedHubUser seeds a Hub user of the number, with its handle, and removes it
// and the rows about it after t.
func SeedHubUser(
	t *testing.T, owner *pgxpool.Pool, number int32,
) (pgtype.UUID, string) {
	t.Helper()
	ctx := context.Background()
	did := NewID(t)
	text := dbvalue.FormatUUID(did)
	raw := hex.EncodeToString(did.Bytes[10:])
	handle := raw[:8] + "-" + raw[:11]
	if _, err := owner.Exec(ctx, `INSERT INTO vetchium.hub_users
        (hub_user_did, handle, email_address, email_digest, display_name,
         password_hash, resident_country, hub_plan_oid, country_shard_id)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Family',
                'test-hash', 'SG', 'hub-free-tier', $4)`,
		did, handle, "family-"+text+"@example.com", number); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM vetchium.audit_events
             WHERE subject_hub_user_did::text = $1 OR actor_id = $1`,
			`DELETE FROM vetchium.hub_user_count_deltas
             WHERE hub_user_did::text = $1`,
			`DELETE FROM vetchium.hub_users WHERE hub_user_did::text = $1`,
		} {
			_, _ = owner.Exec(ctx, sql, text)
		}
	})
	return did, handle
}
