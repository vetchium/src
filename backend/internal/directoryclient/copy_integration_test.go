package directoryclient_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/directoryclient"
	"backend/internal/directoryclient/directorytest"
)

func TestOnlyRemoteAccountsAreKeptIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	const remote = "01999999-0000-7000-8000-00000000c0de"
	const local = "01999999-0000-7000-8000-00000000c0df"
	forget := func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM
			vetchium.account_country_shards WHERE account_did IN ($1, $2)`,
			remote, local); err != nil {
			t.Fatal(err)
		}
	}
	forget()
	t.Cleanup(forget)

	var lookups atomic.Int32
	server := httptest.NewServer(directorytest.Handler(
		func(w http.ResponseWriter, _ *http.Request) {
			lookups.Add(1)
			did, tenant := remote, directoryspec.TenantID("usa1")
			if lookups.Load() > 1 {
				did, tenant = local, "sgp"
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"principal_type":"hub_user",` +
				`"principal_did":"` + did + `","country_shard_id":` +
				shardNumber(tenant) + `,"country_shard_version":1}`))
		}))
	t.Cleanup(server.Close)

	client := directoryclient.New(server.URL, "", "secret", time.Second)
	client.UseTenantCopy(pool, "sgp", "directoryclient-test", slog.Default())
	resolve := func(did string) directoryspec.TenantID {
		route, details, err := client.ResolvePrincipal(t.Context(),
			directoryspec.ResolvePrincipalRequest{
				PrincipalType: directoryspec.PrincipalHubUser,
				PrincipalDID:  directoryspec.PrincipalDID(did),
			})
		if err != nil || details != nil {
			t.Fatalf("resolve %s = %v, %v", did, details, err)
		}
		return route.HomeTenantID
	}

	for range 3 {
		if got := resolve(remote); got != "usa1" {
			t.Fatalf("remote tenant = %s", got)
		}
	}
	if got := lookups.Load(); got != 1 {
		t.Fatalf("directory calls for a known remote account = %d", got)
	}
	for range 2 {
		if got := resolve(local); got != "sgp" {
			t.Fatalf("local tenant = %s", got)
		}
	}
	if got := lookups.Load(); got != 3 {
		t.Fatalf("directory calls after two local reads = %d", got)
	}
}

func shardNumber(tenant directoryspec.TenantID) string {
	return strconv.Itoa(int(directorytest.ShardOf(tenant)))
}
