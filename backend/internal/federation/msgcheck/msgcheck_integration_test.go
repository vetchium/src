package msgcheck_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
	"backend/internal/directoryclient/directorytest"
	"backend/internal/federation/msgcheck"
	"backend/internal/shardtest"
)

// A tenant checks the sender of a message from an account that it already
// knows while the directory is down, and cannot tell for any other
// (CS-CPY-003, CS-MSG-003).
func TestKnownAccountsAreCheckedWithoutTheDirectoryIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	known, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM
            vetchium.account_country_shards WHERE account_did = $1`, known)
	})
	number := int32(directorytest.ShardOf("usa1"))
	server := httptest.NewServer(directorytest.Handler(
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"principal_type":"hub_user",` +
				`"principal_did":"` + dbvalue.FormatUUID(known) +
				`","country_shard_id":` + strconv.Itoa(int(number)) +
				`,"country_shard_version":1}`))
		}))
	t.Cleanup(server.Close)
	client := directoryclient.New(server.URL, "", "secret", time.Second)
	client.UseTenantCopy(pool, "sgp", "msgcheck-test", slog.Default())
	checker := msgcheck.New(shardtest.Holders{}, client)
	has := func(account string, claimed int32) (bool, error) {
		did, err := dbvalue.ParseUUID(account)
		if err != nil {
			t.Fatal(err)
		}
		return checker.HasNumber(
			t.Context(), directoryspec.PrincipalHubUser, did, claimed,
		)
	}

	if ok, err := has(dbvalue.FormatUUID(known), number); err != nil || !ok {
		t.Fatalf("looked up account = %v, %v", ok, err)
	}
	server.Close()
	if ok, err := has(dbvalue.FormatUUID(known), number); err != nil || !ok {
		t.Fatalf("known account, directory down = %v, %v", ok, err)
	}
	if ok, err := has(dbvalue.FormatUUID(known), number+1); err != nil || ok {
		t.Fatalf("known account, another number = %v, %v", ok, err)
	}
	if ok, err := has(dbvalue.FormatUUID(unknown), number); err == nil || ok {
		t.Fatalf("unknown account, directory down = %v, %v", ok, err)
	}
}
