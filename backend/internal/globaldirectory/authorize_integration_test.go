package globaldirectory

import (
	"context"
	"testing"
	"time"

	"backend/internal/directoryclient/directorytest"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"
)

// A command is authorized by the tenant that holds the account's
// country_shard, and a refusal is not stored (CS-DIR-002, CS-DIR-004).
func TestCommandsFollowTheCountryShard(t *testing.T) {
	pool := newHubEmailTestPool(t)
	ctx := context.Background()
	service := New(pool, testDigestKeyID)
	usa1 := directorytest.ShardOf("usa1")
	expires := time.Now().Add(time.Hour)
	const unknownShard = directoryspec.CountryShardID(9999)

	did := hub.HubUserDID(uuidFor("moved-user"))
	noDID := hub.HubUserDID(uuidFor("nobody"))
	orgDID := orgs.OrgDID(uuidFor("moved-org"))
	noOrgDID := orgs.OrgDID(uuidFor("no-org"))
	alias := directoryspec.HubAlias("moved-alias")
	commandID := func(label string) directoryspec.CommandID {
		return directoryspec.CommandID(uuidFor("command-" + label))
	}
	changeID := commandID("change")

	// send runs one command as caller; unknown names a number (reserve) or an
	// account that the directory does not hold.
	type send func(
		caller directoryspec.TenantID, unknown bool,
	) (*problem.Details, error)
	hubDID := func(unknown bool) hub.HubUserDID {
		if unknown {
			return noDID
		}
		return did
	}
	org := func(unknown bool) orgs.OrgDID {
		if unknown {
			return noOrgDID
		}
		return orgDID
	}
	shard := func(unknown bool) directoryspec.CountryShardID {
		if unknown {
			return unknownShard
		}
		return usa1
	}
	mismatch := coordinatorproblem.DirectoryCallerTenantMismatchError.Type
	noAccount := coordinatorproblem.DirectoryStateConflictError.Type

	// The commands run in this order: each one needs the state that the
	// earlier ones left.
	commands := []struct {
		name    string
		unknown string
		send    send
	}{
		{"reserve Hub principal", mismatch, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.ReserveHubPrincipal(ctx, caller,
				directoryspec.ReserveHubPrincipalRequest{
					CommandID: commandID("reserve-hub"), HubUserDID: did,
					Handle: "abcde000-0123456789a", CountryShardID: shard(unknown),
					ProvisioningExpiresAt: expires,
					AccountEmailDigest:    digestFor("move"),
					DigestKeyID:           testDigestKeyID,
				})
			return outcome.Problem, err
		}},
		{"activate Hub principal", noAccount, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.ActivateHubPrincipal(ctx, caller,
				directoryspec.ActivateHubPrincipalRequest{
					CommandID: commandID("activate-hub"), HubUserDID: hubDID(unknown),
				})
			return outcome.Problem, err
		}},
		{"set Hub alias", noAccount, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.SetHubAlias(ctx, caller,
				directoryspec.SetHubAliasRequest{
					CommandID: commandID("alias"), HubUserDID: hubDID(unknown),
					ProfileAlias: &alias,
				})
			return outcome.Problem, err
		}},
		{"reserve account email change", noAccount, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.ReserveHubAccountEmailChange(ctx, caller,
				directoryspec.ReserveHubAccountEmailChangeRequest{
					CommandID: commandID("reserve-email"), ChangeID: changeID,
					HubUserDID: hubDID(unknown), NewEmailDigest: digestFor("new"),
					NotAfter: expires, DigestKeyID: testDigestKeyID,
				})
			return outcome.Problem, err
		}},
		{"finalize account email change", noAccount, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.FinalizeHubAccountEmailChange(ctx, caller,
				directoryspec.FinalizeHubAccountEmailChangeRequest{
					CommandID: commandID("finalize-email"), ChangeID: changeID,
					HubUserDID: hubDID(unknown),
				})
			return outcome.Problem, err
		}},
		{"abandon account email change", noAccount, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.AbandonHubAccountEmailChange(ctx, caller,
				directoryspec.AbandonHubAccountEmailChangeRequest{
					CommandID:  commandID("abandon-email"),
					ChangeID:   commandID("abandoned-change"),
					HubUserDID: hubDID(unknown), NotAfter: expires,
				})
			return outcome.Problem, err
		}},
		{"reserve Org principal", mismatch, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.ReserveOrgPrincipal(ctx, caller,
				directoryspec.ReserveOrgPrincipalRequest{
					CommandID: commandID("reserve-org"), OrgDID: orgDID,
					Domain: "moved.example", CountryShardID: shard(unknown),
					ProvisioningExpiresAt: expires,
				})
			return outcome.Problem, err
		}},
		{"activate Org principal", noAccount, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.ActivateOrgPrincipal(ctx, caller,
				directoryspec.ActivateOrgPrincipalRequest{
					CommandID: commandID("activate-org"), OrgDID: org(unknown),
				})
			return outcome.Problem, err
		}},
		{"release Org domain", noAccount, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.ReleaseOrgDomain(ctx, caller,
				directoryspec.ReleaseOrgDomainRequest{
					CommandID: commandID("release-domain"), OrgDID: org(unknown),
					Domain: "moved.example",
				})
			return outcome.Problem, err
		}},
		{"claim Org domain", noAccount, func(
			caller directoryspec.TenantID, unknown bool,
		) (*problem.Details, error) {
			outcome, err := service.ClaimOrgDomain(ctx, caller,
				directoryspec.ClaimOrgDomainRequest{
					CommandID: commandID("claim-domain"), OrgDID: org(unknown),
					Domain: "claimed.example",
				})
			return outcome.Problem, err
		}},
	}

	ledgerRows := func() int {
		t.Helper()
		var rows int
		if err := pool.QueryRow(ctx, `SELECT count(*)
            FROM vetchium.global_command_ledger`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	moveTo := func(tenant directoryspec.TenantID) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE vetchium.country_shards
            SET tenant_id = $2, version = version + 1
            WHERE country_shard_id = $1`, usa1, string(tenant)); err != nil {
			t.Fatal(err)
		}
	}

	for _, command := range commands {
		t.Run(command.name, func(t *testing.T) {
			expect := func(
				step string, caller directoryspec.TenantID, unknown bool,
				problemType string, newRows int,
			) {
				t.Helper()
				before := ledgerRows()
				details, err := command.send(caller, unknown)
				if err != nil {
					t.Fatalf("%s: %v", step, err)
				}
				got := ""
				if details != nil {
					got = details.Type
				}
				if got != problemType {
					t.Fatalf("%s: problem %q, want %q", step, got, problemType)
				}
				if rows := ledgerRows() - before; rows != newRows {
					t.Fatalf("%s: %d new ledger rows, want %d", step, rows, newRows)
				}
			}
			expect("wrong tenant", "sgp", false, mismatch, 0)
			expect("unknown number or account", "usa1", true, command.unknown, 0)
			// Neither refusal was stored, so the same command id still works.
			expect("right tenant", "usa1", false, "", 1)
			moveTo("aus1")
			defer moveTo("usa1")
			expect("replay from the old tenant", "usa1", false, mismatch, 0)
			expect("replay from the new tenant", "aus1", false, "", 0)
		})
		if t.Failed() {
			return
		}
	}
}
