package globaldirectory

import (
	"context"
	"testing"
	"time"

	"backend/internal/directoryclient/directorytest"

	directoryspec "github.com/vetchium/src/typespec/directory"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"
)

// A command is authorized by the tenant that holds the account's
// country_shard, and a refusal is not stored.
func TestCommandsFollowTheCountryShard(t *testing.T) {
	pool := newHubEmailTestPool(t)
	ctx := context.Background()
	service := New(pool, testDigestKeyID)
	usa1 := directorytest.ShardOf("usa1")

	reserve := directoryspec.ReserveHubPrincipalRequest{
		CommandID:             "4569b853-4778-4e67-a635-5f41b06585f5",
		HubUserDID:            "018f7e32-7b5a-7d31-8fd0-f7e2a852f144",
		Handle:                "abcde000-0123456789a",
		CountryShardID:        usa1,
		ProvisioningExpiresAt: time.Now().Add(time.Hour),
		AccountEmailDigest:    digestFor("move"),
		DigestKeyID:           testDigestKeyID,
	}
	mismatch := coordinatorproblem.DirectoryCallerTenantMismatchError.Type
	expect := func(name string, outcome Outcome, err error, problemType string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := ""
		if outcome.Problem != nil {
			got = outcome.Problem.Type
		}
		if got != problemType {
			t.Fatalf("%s: problem %q, want %q", name, got, problemType)
		}
	}

	outcome, err := service.ReserveHubPrincipal(ctx, "sgp", reserve)
	expect("reserve in another tenant's number", outcome, err, mismatch)
	unknown := reserve
	unknown.CountryShardID = 9999
	outcome, err = service.ReserveHubPrincipal(ctx, "usa1", unknown)
	expect("reserve an unknown number", outcome, err, mismatch)
	// Neither refusal was stored, so the same command id still works.
	outcome, err = service.ReserveHubPrincipal(ctx, "usa1", reserve)
	expect("reserve", outcome, err, "")
	if outcome.Principal.CountryShardID != usa1 ||
		outcome.Principal.CountryShardVersion != 1 {
		t.Fatalf("answer = %+v", outcome.Principal)
	}

	activate := directoryspec.ActivateHubPrincipalRequest{
		CommandID:  "6169b853-4778-4e67-a635-5f41b06585f5",
		HubUserDID: reserve.HubUserDID,
	}
	outcome, err = service.ActivateHubPrincipal(ctx, "sgp", activate)
	expect("activate from the wrong tenant", outcome, err, mismatch)
	outcome, err = service.ActivateHubPrincipal(ctx, "usa1", activate)
	expect("activate", outcome, err, "")

	if _, err := pool.Exec(ctx, `UPDATE vetchium.country_shards
        SET tenant_id = 'aus1', version = version + 1
        WHERE country_shard_id = $1`, usa1); err != nil {
		t.Fatal(err)
	}
	outcome, err = service.ActivateHubPrincipal(ctx, "usa1", activate)
	expect("replay from the old tenant", outcome, err, mismatch)
	outcome, err = service.ActivateHubPrincipal(ctx, "aus1", activate)
	expect("replay from the new tenant", outcome, err, "")
}
