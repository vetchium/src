// Command profiling-seed writes the accounts of the profiling environment
// straight into the tenant and global databases, so that load tests start
// with users and Orgs without any signup mail. It calls no API and sends no
// mail (PRF-SEED-001).
//
// A seeded account must be indistinguishable from one a signup saga made.
// What the sagas leave, and what this program writes:
//
// Tenant database, a completed Hub signup (internal/hub/signupcompletion):
//   - hub_users: active, with the account email digest, the default or
//     chosen plan, and the billing period of a paid plan;
//   - audit_events: hub.user.created and hub.subscription.created.
//
// Tenant database, a completed Org signup (internal/orgs/signupcompletion):
//   - orgs: active, on a plan;
//   - org_domains: verified, with a verification token;
//   - org_users, org_user_passwords: active users with one shared password;
//   - org_user_permissions: every permission of the catalog for every user,
//     where signup grants only the first user org:superadmin;
//   - org_terms_acceptances: the current terms, accepted by the first user;
//   - audit_events: org.created and org_user.created.
//
// Tenant database, a login (CreateHubSession, CreateOrgSession):
//   - hub_sessions (remembered) and org_sessions, each with a token hash;
//   - hub_users.last_login_at and org_users.last_login_at;
//   - audit_events: hub.session.created and org.session.created.
//
// Global database, the reserve and activate commands
// (internal/globaldirectory):
//   - hub_principals and org_principals: active, directory version 2;
//   - hub_profile_slugs: the handle;
//   - hub_account_email_claims: active, with the keyed email digest;
//   - org_domains: the Org's domain;
//   - global_audit_events: one event for each command.
//
// Rows skipped, with the reason:
//   - hub_signup_requests, hub_signup_completions, org_signup_requests,
//     org_signup_completions: the pending-saga rows. No read of a completed
//     account depends on them, and a completion row holds no data after it
//     completes.
//   - global_command_ledger: the replay ledger of commands. Nobody replays
//     these commands.
//   - global_outbox_events: no program reads it.
//
// HUB_USERS, ORGS, and ORG_USERS are target totals for each region. The
// seeder inserts only the accounts that the databases lack, so a run with
// larger totals extends the data of an earlier run. It refuses a database
// that holds more than the targets, numbers that are not 1..n, or an Org with
// another user count. Session tokens derive from a per-deploy key, so each run
// lists the tokens of every account, old and new, in the accounts file.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "profiling-seed:", err)
		os.Exit(2)
	}
	if err := run(ctx, log, cfg); err != nil {
		fmt.Fprintln(os.Stderr, "profiling-seed:", err)
		os.Exit(1)
	}
}
