package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	hubsubscriptions "github.com/vetchium/src/typespec/hub/subscriptions"
	orgsubscriptions "github.com/vetchium/src/typespec/orgs/subscriptions"

	"backend/internal/credentials"
	tenantsqlc "backend/internal/db/sqlc"
	globalsqlc "backend/internal/globaldb/sqlc"
	"backend/internal/identitydigest"
)

const testPassword = "profiling-test-password"

func scratchPool(t *testing.T, variable string) *pgxpool.Pool {
	t.Helper()
	databaseURL := os.Getenv(variable)
	if databaseURL == "" {
		t.Skip(variable + " is not set")
	}
	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// addCountryShards gives the directory and the tenant the rows that
// country-shards apply adds before a profiling seed.
func addCountryShards(t *testing.T, tenant, global *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	for _, region := range regionTable {
		for _, country := range region.countries {
			if _, err := global.Exec(ctx, `
				INSERT INTO vetchium.country_shards (data_country, tenant_id)
				VALUES ($1, $2)
				ON CONFLICT DO NOTHING`, country, region.id); err != nil {
				t.Fatal(err)
			}
			var number int32
			if err := global.QueryRow(ctx, `
				SELECT country_shard_id FROM vetchium.country_shards
				WHERE data_country = $1 AND tenant_id = $2`,
				country, region.id).Scan(&number); err != nil {
				t.Fatal(err)
			}
			if _, err := tenant.Exec(ctx, `
				INSERT INTO vetchium.country_shards (
					country_shard_id, data_country, tenant_id, version
				) VALUES ($1, $2, $3, 1)
				ON CONFLICT DO NOTHING`, number, country, region.id); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// removeSeeded deletes what the seeder wrote. The scratch databases are
// shared, and the owner role is exempt from the audit trigger.
func removeSeeded(t *testing.T, tenant, global *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	for _, statement := range []string{
		`DELETE FROM vetchium.account_country_shards WHERE account_did IN (
			SELECT hub_user_did FROM vetchium.hub_users WHERE handle LIKE 'prf%00-%'
			UNION ALL
			SELECT org_did FROM vetchium.orgs WHERE display_name LIKE 'Profiling Org %')`,
		`DELETE FROM vetchium.hub_users WHERE handle LIKE 'prf%00-%'`,
		`DELETE FROM vetchium.orgs WHERE display_name LIKE 'Profiling Org %'`,
		`DELETE FROM vetchium.audit_events WHERE source = 'profiling-seed'`,
	} {
		if _, err := tenant.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	// Handles are permanent, so a row delete cannot remove them.
	if _, err := global.Exec(ctx, `TRUNCATE
		vetchium.global_audit_events,
		vetchium.hub_account_email_claims,
		vetchium.hub_account_email_change_reservations,
		vetchium.hub_profile_slugs,
		vetchium.hub_principals,
		vetchium.org_domains,
		vetchium.org_principals`); err != nil {
		t.Fatal(err)
	}
}

// seedEnvironment writes the secrets and configuration of a scratch run and
// returns a loader of configs for the given totals.
func seedEnvironment(t *testing.T) (
	load func(hubUsers, orgs, orgUsers string) (config, error),
	accountsPath string,
) {
	t.Helper()
	secrets := t.TempDir()
	for name, value := range map[string]string{
		"identity_digest_key":     "test-digest-secret\n",
		"profiling_user_password": testPassword,
		"profiling_session_key":   "test-session-key\n",
	} {
		if err := os.WriteFile(filepath.Join(secrets, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	configDir := t.TempDir()
	for _, region := range []string{"sgp", "deu"} {
		if err := os.MkdirAll(filepath.Join(configDir, region), 0o700); err != nil {
			t.Fatal(err)
		}
		const body = `{"hubAPIServer": {"offeredPlans": ["hub-free-tier", "hub-silver-tier"]},
			"orgBilling": {"offeredPlans": ["org-free-tier", "org-silver-tier", "org-gold-tier"]}}`
		if err := os.WriteFile(
			filepath.Join(configDir, region, "config.json"), []byte(body), 0o600,
		); err != nil {
			t.Fatal(err)
		}
	}
	accountsPath = filepath.Join(t.TempDir(), "accounts.json")
	return func(hubUsers, orgs, orgUsers string) (config, error) {
		environment := map[string]string{
			"PROFILING_GLOBAL_DSN":    os.Getenv("GLOBAL_DATABASE_URL"),
			"PROFILING_SGP_DSN":       os.Getenv("TENANT_DATABASE_URL"),
			"PROFILING_DEU_DSN":       os.Getenv("TENANT_DATABASE_URL"),
			"PROFILING_SGP_BASE_URL":  "http://192.0.2.2",
			"PROFILING_DEU_BASE_URL":  "http://192.0.2.3",
			"PROFILING_SECRETS_DIR":   secrets,
			"PROFILING_CONFIG_DIR":    configDir,
			"PROFILING_ACCOUNTS_FILE": accountsPath,
			"HUB_USERS":               hubUsers,
			"ORGS":                    orgs,
			"ORG_USERS":               orgUsers,
		}
		return loadConfig(func(name string) string { return environment[name] })
	}, accountsPath
}

func quietLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestSeedIsAdditive(t *testing.T) {
	tenantPool := scratchPool(t, "TENANT_DATABASE_URL")
	globalPool := scratchPool(t, "GLOBAL_DATABASE_URL")
	addCountryShards(t, tenantPool, globalPool)
	removeSeeded(t, tenantPool, globalPool)
	t.Cleanup(func() { removeSeeded(t, tenantPool, globalPool) })
	load, accountsPath := seedEnvironment(t)
	ctx := context.Background()

	small, err := load("3", "1", "2")
	if err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, quietLog(), small); err != nil {
		t.Fatal(err)
	}
	first := readAccounts(t, accountsPath)
	var hubRows, orgRows int
	count := func() {
		if err := tenantPool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM vetchium.hub_users WHERE handle LIKE 'prf%00-%'),
			(SELECT count(*) FROM vetchium.orgs WHERE display_name LIKE 'Profiling Org %')`,
		).Scan(&hubRows, &orgRows); err != nil {
			t.Fatal(err)
		}
	}
	count()
	if hubRows != 6 || orgRows != 2 {
		t.Fatalf("after 3 and 1: %d Hub users, %d Orgs, want 6 and 2", hubRows, orgRows)
	}

	// The same totals again change nothing and rewrite the same file.
	if err := run(ctx, quietLog(), small); err != nil {
		t.Fatalf("repeat run: %v", err)
	}
	if again := readAccounts(t, accountsPath); !reflect.DeepEqual(first, again) {
		t.Fatal("a repeat run changed accounts.json")
	}
	count()
	if hubRows != 6 || orgRows != 2 {
		t.Fatalf("repeat run inserted rows: %d Hub users, %d Orgs", hubRows, orgRows)
	}

	big, err := load("5", "2", "2")
	if err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, quietLog(), big); err != nil {
		t.Fatal(err)
	}
	count()
	if hubRows != 10 || orgRows != 4 {
		t.Fatalf("after 5 and 2: %d Hub users, %d Orgs, want 10 and 4", hubRows, orgRows)
	}
	second := readAccounts(t, accountsPath)
	for region, before := range first.Regions {
		after := second.Regions[region]
		if len(after.HubUsers) != 5 || len(after.Orgs) != 2 {
			t.Fatalf("%s: %d Hub users and %d Orgs listed, want 5 and 2",
				region, len(after.HubUsers), len(after.Orgs))
		}
		if !reflect.DeepEqual(before.HubUsers, after.HubUsers[:3]) ||
			!reflect.DeepEqual(before.Orgs, after.Orgs[:1]) {
			t.Fatalf("%s: tokens of the first accounts changed", region)
		}
		for _, user := range after.HubUsers {
			if _, err := tenantsqlc.New(tenantPool).AuthenticateHubSession(
				ctx, credentials.TokenHash(user.Token),
			); err != nil {
				t.Fatalf("%s %s: session: %v", region, user.Handle, err)
			}
		}
		for _, org := range after.Orgs {
			for _, user := range org.Users {
				if _, err := tenantsqlc.New(tenantPool).AuthenticateOrgSession(
					ctx, credentials.TokenHash(user.Token),
				); err != nil {
					t.Fatalf("%s: session: %v", user.Email, err)
				}
			}
		}
	}

	// A smaller target, or another Org size, is refused before any write.
	for _, totals := range [][3]string{{"4", "2", "2"}, {"5", "1", "2"}, {"5", "2", "3"}} {
		cfg, err := load(totals[0], totals[1], totals[2])
		if err != nil {
			t.Fatal(err)
		}
		err = run(ctx, quietLog(), cfg)
		if err == nil || !strings.Contains(err.Error(), "sgp") && !strings.Contains(err.Error(), "deu") {
			t.Fatalf("totals %v: error = %v, want a refusal naming a region", totals, err)
		}
	}
	count()
	if hubRows != 10 || orgRows != 4 {
		t.Fatalf("a refused run wrote rows: %d Hub users, %d Orgs", hubRows, orgRows)
	}
}

func TestSeedProducesAccountsThatSignIn(t *testing.T) {
	tenantPool := scratchPool(t, "TENANT_DATABASE_URL")
	globalPool := scratchPool(t, "GLOBAL_DATABASE_URL")
	addCountryShards(t, tenantPool, globalPool)
	removeSeeded(t, tenantPool, globalPool)
	t.Cleanup(func() { removeSeeded(t, tenantPool, globalPool) })

	load, accountsPath := seedEnvironment(t)
	cfg, err := load("3", "2", "2")
	if err != nil {
		t.Fatal(err)
	}
	log := quietLog()
	ctx := context.Background()
	if err := run(ctx, log, cfg); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(accountsPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("accounts file mode = %v, want 0600", info.Mode().Perm())
	}
	accounts := readAccounts(t, accountsPath)

	tenantQueries := tenantsqlc.New(tenantPool)
	globalQueries := globalsqlc.New(globalPool)
	digestKey := identitydigest.NewKey("test-digest-secret")
	for region, home := range accounts.Regions {
		if len(home.HubUsers) != 3 || len(home.Orgs) != 2 {
			t.Fatalf("%s: %d Hub users and %d Orgs, want 3 and 2",
				region, len(home.HubUsers), len(home.Orgs))
		}
		for number, user := range home.HubUsers {
			session, err := tenantQueries.AuthenticateHubSession(
				ctx, credentials.TokenHash(user.Token),
			)
			if err != nil {
				t.Fatalf("%s %s: session: %v", region, user.Handle, err)
			}
			login, err := tenantQueries.GetHubUserForLogin(
				ctx, hubEmail(region, number+1),
			)
			if err != nil {
				t.Fatal(err)
			}
			if login.HubUserDid != session.HubUserDid || login.Handle != user.Handle {
				t.Fatalf("%s: session and login name different users", user.Handle)
			}
			if login.HubUserState != tenantsqlc.VetchiumHubUserStateActive {
				t.Fatalf("%s: state = %s", user.Handle, login.HubUserState)
			}
			if err := credentials.ComparePassword(login.PasswordHash, testPassword); err != nil {
				t.Fatalf("%s: password does not verify: %v", user.Handle, err)
			}
			slug, err := globalQueries.ResolveProfileSlug(ctx, user.Handle)
			if err != nil {
				t.Fatalf("%s: handle does not resolve: %v", user.Handle, err)
			}
			shard, err := globalQueries.GetCountryShard(ctx, slug.CountryShardID)
			if err != nil || shard.TenantID != region ||
				slug.HubUserDid != session.HubUserDid {
				t.Fatalf("%s: resolves to %s", user.Handle, shard.TenantID)
			}
			claim, err := globalQueries.ResolveHubAccountEmail(
				ctx, digestKey.HubAccountEmail(hubEmail(region, number+1)),
			)
			if err != nil || claim.HubUserDid != session.HubUserDid {
				t.Fatalf("%s: email claim: %v", user.Handle, err)
			}
			plan, err := tenantQueries.GetHubMySubscription(
				ctx, tenantsqlc.GetHubMySubscriptionParams{
					HubSessionID: session.HubSessionID,
					HubUserDid:   session.HubUserDid,
				},
			)
			if err != nil {
				t.Fatal(err)
			}
			if plan.HubPlanOid != string(hubsubscriptions.SilverTier) {
				t.Fatalf("%s: plan = %s", user.Handle, plan.HubPlanOid)
			}
		}
		for orgNumber, org := range home.Orgs {
			if org.Domain != orgDomain(region, orgNumber+1) || len(org.Users) != 2 {
				t.Fatalf("%s: unexpected Org %+v", region, org)
			}
			resolved, err := globalQueries.ResolveOrgDomain(ctx, org.Domain)
			if err != nil {
				t.Fatalf("%s: global domain: %v", org.Domain, err)
			}
			shard, err := globalQueries.GetCountryShard(ctx, resolved.CountryShardID)
			if err != nil || shard.TenantID != region {
				t.Fatalf("%s: global domain: %+v, %v", org.Domain, resolved, err)
			}
			for _, user := range org.Users {
				session, err := tenantQueries.AuthenticateOrgSession(
					ctx, credentials.TokenHash(user.Token),
				)
				if err != nil {
					t.Fatalf("%s: session: %v", user.Email, err)
				}
				if len(session.Permissions) < 11 ||
					!contains(session.Permissions, "org:superadmin") {
					t.Fatalf("%s: permissions = %v", user.Email, session.Permissions)
				}
				login, err := tenantQueries.GetOrgUserForLogin(
					ctx, tenantsqlc.GetOrgUserForLoginParams{
						EmailAddress: user.Email, Domain: org.Domain,
					},
				)
				if err != nil {
					t.Fatalf("%s: login: %v", user.Email, err)
				}
				if login.OrgUserID != session.OrgUserID {
					t.Fatalf("%s: session and login name different users", user.Email)
				}
				if err := credentials.ComparePassword(login.PasswordHash, testPassword); err != nil {
					t.Fatalf("%s: password does not verify: %v", user.Email, err)
				}
			}
		}
	}
	checkOrgRows(t, tenantPool)
	checkCountryShards(t, tenantPool)

	if accounts.Password != testPassword {
		t.Fatal("accounts.json does not hold the password of the seeded users")
	}
	for region, home := range accounts.Regions {
		first, second := home.Orgs[0], home.Orgs[1]
		if len(first.Invitations) != invitations || len(second.Invitations) != 0 {
			t.Fatalf("%s: %d and %d invitations, want %d and 0", region,
				len(first.Invitations), len(second.Invitations), invitations)
		}
		if _, err := tenantQueries.LockOrgForInvitation(
			ctx, credentials.TokenHash(first.Invitations[0]),
		); err != nil {
			t.Fatalf("%s: the invitation cannot be accepted: %v", region, err)
		}
	}
}

// checkCountryShards requires two numbers in each tenant's accounts, and the
// number of each account among those that another tenant looked up.
func checkCountryShards(t *testing.T, tenant *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	for _, region := range regionTable {
		var numbers int
		if err := tenant.QueryRow(ctx, `
			SELECT count(DISTINCT country_shard_id) FROM vetchium.hub_users
			WHERE starts_with(handle, $1)`, handlePrefix(region.id),
		).Scan(&numbers); err != nil {
			t.Fatal(err)
		}
		if numbers != 2 {
			t.Fatalf("%s: Hub users have %d numbers, want 2", region.id, numbers)
		}
	}
	var remembered int
	if err := tenant.QueryRow(ctx, `
		SELECT count(*) FROM vetchium.account_country_shards AS r
		JOIN (
			SELECT hub_user_did AS did, country_shard_id FROM vetchium.hub_users
			UNION ALL
			SELECT org_did, country_shard_id FROM vetchium.orgs
		) AS a ON a.did = r.account_did
			AND a.country_shard_id = r.country_shard_id`,
	).Scan(&remembered); err != nil {
		t.Fatal(err)
	}
	// 3 Hub users and 2 Orgs of each of the two tenants.
	if remembered != 10 {
		t.Fatalf("%d remembered numbers, want 10", remembered)
	}
}

func checkOrgRows(t *testing.T, tenant *pgxpool.Pool) {
	t.Helper()
	var verified, onGold, accepted int
	if err := tenant.QueryRow(context.Background(), `
		SELECT
		    count(*) FILTER (WHERE d.domain_state = 'verified'),
		    count(*) FILTER (WHERE o.org_plan_oid = $1
		        AND o.org_billing_interval = 'year'),
		    count(t.org_did)
		FROM vetchium.orgs AS o
		JOIN vetchium.org_domains AS d USING (org_did)
		LEFT JOIN vetchium.org_terms_acceptances AS t USING (org_did)
		WHERE o.org_state = 'active'
		  AND d.domain LIKE '%.profiling.test'`,
		string(orgsubscriptions.GoldTier),
	).Scan(&verified, &onGold, &accepted); err != nil {
		t.Fatal(err)
	}
	if verified != 4 || onGold != 4 || accepted != 4 {
		t.Fatalf("verified %d, gold %d, terms %d; want 4 each",
			verified, onGold, accepted)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func readAccounts(t *testing.T, path string) accountsFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var accounts accountsFile
	if err := json.Unmarshal(data, &accounts); err != nil {
		t.Fatal(err)
	}
	return accounts
}
