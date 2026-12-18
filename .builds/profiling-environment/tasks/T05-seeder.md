# T05 Backend: Seed profiling accounts and sessions

## Requirements

PRF-SEED-001 to PRF-SEED-007

## Guides

`agent-guides/profiling.md`, `database.md`, `federation.md`, `hub-signup.md`,
`hub-subscriptions.md`, `orgs.md`, `org-subscriptions.md`, `authorization.md`,
`go.md`, `writing.md`.

## Exemplars

- What a completed Hub signup writes: `backend/internal/hub/signupcompletion/`
  (tenant side) and the coordinator's reserve and activate command handlers in
  `backend/internal/globalcoordinator/` and `backend/internal/globaldirectory/`
  (global side: `hub_principals`, `hub_profile_slugs`,
  `hub_account_email_claims`, `global_command_ledger`, audit and outbox rows).
- What a completed Org signup writes: `backend/internal/orgs/signupcompletion/`
  and the coordinator's org handlers (`org_principals`, `org_domains`).
- Sessions and passwords: `backend/internal/credentials/credentials.go`
  (token format, SHA-256, bcrypt cost), `backend/internal/middleware/portal_auth.go`
  (how a session is looked up), the Hub and Org login handlers.
- Email digests: `backend/internal/identitydigest/`.
- Integration tests on scratch databases: `backend/internal/db/hub_signup_integration_test.go`,
  `backend/internal/db/org_integration_test.go`, and how `make test-go` passes
  their database URLs (`db/with-scratch-databases.sh`).
- sqlc entries: `backend/sqlc.yaml`; the `sqlc` target in the root `Makefile`.

## Steps

1. List every row, in both databases, that a completed Hub signup and a
   completed Org signup leave, including plan or subscription rows, Org roles,
   and verified domains. Write the list as a comment at the top of
   `backend/cmd/profiling-seed/main.go`. Skip pending-saga rows
   (`hub_signup_requests`, `hub_signup_completions`, command ledger) unless a
   later read depends on them; record each skip and its reason in the comment.
2. Add two `backend/sqlc.yaml` entries: tenant schema `../db/migrations` with
   queries `cmd/profiling-seed/queries/tenant` into
   `cmd/profiling-seed/internal/tenantdb`, and global schema
   `../db/global-migrations` with queries `cmd/profiling-seed/queries/global`
   into `cmd/profiling-seed/internal/globaldb`. Copy the overrides of the
   existing entries. Make the root `sqlc` target empty and regenerate both new
   directories, and keep them out of git like the existing sqlc output.
3. Write bulk insert queries with `unnest` array parameters, 1000 rows per
   batch, one transaction per batch, per PRF-SEED-004.
4. `main.go` reads: `PROFILING_GLOBAL_DSN`, `PROFILING_SGP_DSN`,
   `PROFILING_DEU_DSN`, `PROFILING_SECRETS_DIR` (identity digest key,
   `profiling_user_password`), `PROFILING_CONFIG_DIR` (`deploy/profiling`, for
   each tenant's offered Hub and Org plans), `PROFILING_ACCOUNTS_FILE`,
   `PROFILING_SGP_BASE_URL`, `PROFILING_DEU_BASE_URL`, `HUB_USERS`, `ORGS`,
   `ORG_USERS` (defaults per PRF-SEED-005). Fail with the variable's name when
   one is missing or invalid.
5. Hash the shared password once (PRF-SEED-003). Generate handles, emails, and
   domains per PRF-SEED-005, plans and roles per PRF-SEED-006, and one
   remembered 365-day session per user per PRF-SEED-007. Seed both regions
   concurrently.
6. Write `accounts.json` per PRF-SEED-007:
   `{"regions": {"sgp": {"baseURL": "...", "hubUsers": [{"handle": "...", "token": "..."}], "orgs": [{"domain": "...", "users": [{"email": "...", "token": "..."}]}]}, "deu": {...}}}`.
   Mode 0600.
7. Refuse to run when a target database already holds a seeded handle
   (`prf-` prefix): profiling seeds once per deploy.

## Tests

- `backend/cmd/profiling-seed/seed_integration_test.go` on scratch tenant and
  global databases (skips without them, like the existing integration tests):
  seed 3 Hub users and 2 Orgs with 2 users; then, with the production sqlc
  queries in `backend/internal/db/sqlc` and `backend/internal/globaldb/sqlc`,
  assert a minted token resolves to its Hub session and Org session, the Hub
  user's password verifies, the handle resolves in the global directory to
  the right home tenant, and the Org domain is verified.
- Local end-to-end check (not committed): `make dev`, forward each dev
  database to the host with a `alpine/socat` container on the dev network,
  seed with the dev identity digest key, then `curl` an authenticated Hub GET
  and Org GET through `http://sgp.api.vetchium.localhost` with minted tokens,
  and log in through `/api/hub/login` with the shared password. Record the
  result in the Notes.

## Checks

`make sqlc`, `make sql-check`, `make test-go`, `make test-go-static`,
`make test-go-lint`, `make fmt`, `git diff --check`.

## Acceptance

- Seeded accounts log in, call authenticated APIs, and resolve across regions.
- No API call and no mail during seeding.

## Carried over
- T04: Secrets mode: guide PRF-DEP-004 now says 0600 on the control host and 0644 in a 0700 secrets/ directory on hosts (containers run unprivileged). deploy/profiling/Makefile 'render' writes .state/hosts.env so profiling-info needs no IPs. T05/T06 (profiling-seed) should reach each host's PostgreSQL through ssh -L to 127.0.0.1:5432 using POSTGRES_PASSWORD/GLOBAL_POSTGRES_PASSWORD from .state/<host>/.env or .secrets/<tenant>_postgres_password and global_postgres_password, user vetchium_owner, databases tenant_db and global_db. Control-host admin_password and profiling_user_password are in .secrets/ (profiling_user_password is hex, 32 characters).
