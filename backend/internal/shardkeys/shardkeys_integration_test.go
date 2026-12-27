package shardkeys_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/credentials"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/shardkeys"
)

// pools returns the schema owner and the application role, which the audit
// trigger applies to.
func pools(t *testing.T) (*pgxpool.Pool, *pgxpool.Pool) {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	owner, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	return owner, appPool(t)
}

func appPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	config, err := pgxpool.ParseConfig(os.Getenv("TENANT_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE vetchium_app")
		return err
	}
	app, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	return app
}

// numbers returns numbers that no other test uses, and removes their keys.
func numbers(t *testing.T, owner *pgxpool.Pool, count int) []int32 {
	t.Helper()
	first := rand.Int32N(1<<30) + 1000
	found := make([]int32, count)
	for i := range found {
		found[i] = first + int32(i)
	}
	t.Cleanup(func() {
		for _, statement := range []string{
			`DELETE FROM vetchium.country_shard_keys
             WHERE country_shard_id = ANY($1)`,
			`DELETE FROM vetchium.audit_events
             WHERE entity_type = 'country_shard_key'
               AND country_shard_id = ANY($1)`,
		} {
			if _, err := owner.Exec(
				context.Background(), statement, found,
			); err != nil {
				t.Error(err)
			}
		}
	})
	return found
}

type held []int32

func (h held) Held() []directoryspec.CountryShard {
	shards := make([]directoryspec.CountryShard, len(h))
	for i, number := range h {
		shards[i] = directoryspec.CountryShard{
			CountryShardID: directoryspec.CountryShardID(number),
		}
	}
	return shards
}

func tenantSubkey(tenantID string) func(string) [32]byte {
	root := hubauthn.DeriveCredentialKey(tenantID, "secret")
	return func(purpose string) [32]byte {
		return hubauthn.DeriveCredentialSubkey(root, purpose)
	}
}

func keyring(
	app *pgxpool.Pool, tenantID string, shards held, log *slog.Logger,
) *shardkeys.Keyring {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return shardkeys.New(shardkeys.Config{
		Database: app, Portal: shardkeys.Hub,
		TenantSubkey: tenantSubkey(tenantID), Shards: shards,
		TenantID: tenantID, Process: "shardkeys-test", Log: log,
	})
}

func count(t *testing.T, owner *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var found int
	if err := owner.QueryRow(context.Background(), sql, args...).
		Scan(&found); err != nil {
		t.Fatal(err)
	}
	return found
}

const keyRows = `SELECT count(*) FROM vetchium.country_shard_keys
    WHERE country_shard_id = $1`

func encrypt(
	t *testing.T, keys shardkeys.Source, number int32, plaintext string,
) []byte {
	t.Helper()
	key, err := keys.Subkey(context.Background(), number, "totp")
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := credentials.Encrypt(key, []byte(plaintext))
	if err != nil {
		t.Fatal(err)
	}
	return ciphertext
}

func decrypt(
	keys shardkeys.Source, number int32, ciphertext []byte,
) (string, error) {
	key, err := keys.StoredSubkey(context.Background(), number, "totp")
	if err != nil {
		return "", err
	}
	plaintext, err := credentials.Decrypt(key, ciphertext)
	return string(plaintext), err
}

func TestARowOfOneNumberNeedsItsKey(t *testing.T) {
	owner, app := pools(t)
	n := numbers(t, owner, 2)
	keys := keyring(app, "sgp", n, nil)
	keys.Ensure(context.Background())

	ciphertext := encrypt(t, keys, n[0], "secret")
	if _, err := decrypt(keys, n[1], ciphertext); err == nil {
		t.Fatal("the key of another number decrypted the row")
	}
	// Number 0 is the tenant's key, which is no number's key.
	if _, err := decrypt(keys, 0, ciphertext); err == nil {
		t.Fatal("the tenant's key decrypted the row")
	}
	// A new process loads the same key.
	got, err := decrypt(keyring(app, "sgp", n, nil), n[0], ciphertext)
	if err != nil || got != "secret" {
		t.Fatalf("decrypt = %q, %v", got, err)
	}
	for _, number := range n {
		if got := count(t, owner, `SELECT count(*) FROM vetchium.audit_events
            WHERE action = 'country_shard_key.created'
              AND entity_id = 'hub:' || $1::integer::text
              AND country_shard_id = $1`, number); got != 1 {
			t.Errorf("audit events of %d = %d, want 1", number, got)
		}
	}
}

func TestNumberZeroUsesTheTenantKey(t *testing.T) {
	_, app := pools(t)
	keys := keyring(app, "sgp", nil, nil)
	key, err := keys.Subkey(context.Background(), 0, "totp")
	if err != nil || key != tenantSubkey("sgp")("totp") {
		t.Fatalf("number 0 did not answer the tenant's key: %v", err)
	}
}

func TestProcessesThatStartTogetherAgreeOnOneKey(t *testing.T) {
	owner, app := pools(t)
	const rounds = 10
	n := numbers(t, owner, rounds)
	other := appPool(t)
	for _, number := range n {
		processes := []*shardkeys.Keyring{
			keyring(app, "sgp", n, nil), keyring(other, "sgp", n, nil),
		}
		var answers [2][32]byte
		var failures [2]error
		var wait sync.WaitGroup
		start := make(chan struct{})
		for i, process := range processes {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				answers[i], failures[i] = process.Subkey(
					context.Background(), number, "totp",
				)
			}()
		}
		close(start)
		wait.Wait()
		if failures[0] != nil || failures[1] != nil {
			t.Fatal(failures)
		}
		if answers[0] != answers[1] {
			t.Fatal("two processes hold different keys for one number")
		}
		if got := count(t, owner, keyRows, number); got != 1 {
			t.Fatalf("key rows = %d, want 1", got)
		}
	}
}

func TestACopiedKeySealedAgainReadsTheCopiedRows(t *testing.T) {
	owner, app := pools(t)
	ctx := context.Background()
	n := numbers(t, owner, 1)
	ciphertext := encrypt(t, keyring(app, "sgp", n, nil), n[0], "secret")

	var sealed []byte
	if err := owner.QueryRow(ctx, `SELECT sealed_key
        FROM vetchium.country_shard_keys WHERE country_shard_id = $1`, n[0]).
		Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	wrapping := func(tenantID string) [32]byte {
		return tenantSubkey(tenantID)("country-shard-key")
	}
	key, err := shardkeys.Open(wrapping("sgp"), shardkeys.Hub, n[0], sealed)
	if err != nil {
		t.Fatal(err)
	}
	resealed, err := shardkeys.Seal(wrapping("usa1"), shardkeys.Hub, n[0], key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `UPDATE vetchium.country_shard_keys
        SET sealed_key = $2 WHERE country_shard_id = $1`,
		n[0], resealed); err != nil {
		t.Fatal(err)
	}
	got, err := decrypt(keyring(app, "usa1", n, nil), n[0], ciphertext)
	if err != nil || got != "secret" {
		t.Fatalf("decrypt in the new tenant = %q, %v", got, err)
	}
}

func TestAKeyThatDoesNotOpenIsAnErrorAndStays(t *testing.T) {
	owner, app := pools(t)
	ctx := context.Background()
	n := numbers(t, owner, 1)
	encrypt(t, keyring(app, "sgp", n, nil), n[0], "secret")
	stored := func() []byte {
		var sealed []byte
		if err := owner.QueryRow(ctx, `SELECT sealed_key
            FROM vetchium.country_shard_keys WHERE country_shard_id = $1`,
			n[0]).Scan(&sealed); err != nil {
			t.Fatal(err)
		}
		return sealed
	}
	before := stored()

	var output bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&output, nil))
	wrong := keyring(app, "usa1", n, log)
	wrong.Ensure(ctx)
	if _, err := wrong.Subkey(ctx, n[0], "totp"); err == nil {
		t.Fatal("a key that does not open answered")
	}
	if !bytes.Equal(before, stored()) {
		t.Fatal("the stored key was replaced")
	}
	if !strings.Contains(output.String(), "country_shard key not loaded") {
		t.Fatalf("log = %s", output.String())
	}
	key, err := shardkeys.Open(
		tenantSubkey("sgp")("country-shard-key"), shardkeys.Hub, n[0], before,
	)
	if err != nil {
		t.Fatal(err)
	}
	wrapping := tenantSubkey("usa1")("country-shard-key")
	for _, secret := range [][]byte{key[:], before, wrapping[:]} {
		for _, encoded := range []string{
			hex.EncodeToString(secret),
			base64.StdEncoding.EncodeToString(secret),
			string(secret),
			strings.Trim(fmt.Sprintf("%d", secret), "[]"),
		} {
			if strings.Contains(output.String(), encoded) {
				t.Fatal("the log holds key material")
			}
		}
	}
}

func TestNoKeyIsCreatedToReadOrForAnotherTenantsNumber(t *testing.T) {
	owner, app := pools(t)
	ctx := context.Background()
	n := numbers(t, owner, 2)
	keys := keyring(app, "sgp", held{n[0]}, nil)

	if _, err := keys.StoredSubkey(ctx, n[0], "totp"); err == nil {
		t.Fatal("a stored value was read without a key")
	}
	if _, err := keys.Subkey(ctx, n[1], "totp"); err == nil {
		t.Fatal("a key was created for a number that is not held")
	}
	for _, number := range n {
		if got := count(t, owner, keyRows, number); got != 0 {
			t.Errorf("key rows of %d = %d, want 0", number, got)
		}
	}
}

func TestASealedKeyIsBoundToPortalAndNumber(t *testing.T) {
	t.Parallel()
	wrapping := [32]byte{1}
	sealed, err := shardkeys.Seal(wrapping, shardkeys.Hub, 7, [32]byte{2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shardkeys.Open(wrapping, shardkeys.Hub, 7, sealed); err != nil {
		t.Fatal(err)
	}
	if _, err := shardkeys.Open(wrapping, shardkeys.Orgs, 7, sealed); err == nil {
		t.Error("another portal opened the key")
	}
	if _, err := shardkeys.Open(wrapping, shardkeys.Hub, 8, sealed); err == nil {
		t.Error("another number opened the key")
	}
}
