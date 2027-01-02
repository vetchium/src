# T10 Admin API: Suspend and reinstate Orgs

## Requirements

MOD-ORG-001 to MOD-ORG-004, MOD-DEC-001, MOD-GEN-003.

## Guides

`go.md`, `backend.md`, `database.md`, `orgs.md`, `openings.md`,
`marketplace.md`, `moderation.md`.

## Exemplars

- `BeginOrgDomainRelease` and the re-claim statement in `org_domains.sql`.
- `GetOrgUserForLogin` and the session read in `org_auth.sql`.
- `backend/internal/middleware/orgs_auth.go`.

## Steps

1. The effects for an Org in `backend/internal/moderation`.
2. Orgs `login`: find a user of an `admin_suspended` Org, compare the password,
   then refuse with the decision's fields. Forgot password sends nothing.
3. Read each of the 42 uses of `org_state` in `backend/internal/db/queries` and
   decide it for `admin_suspended`. The domain job must select such an Org, and
   must never write its `org_state`. Write the list under `## Notes`.
4. Check the writes that reach a suspended Org from outside: `hub-apply`,
   engagement proposals, provider work, chat requests, and agency messages.
   Refuse each as for an Org with a lost domain. `hub-withdraw` stays open.
5. Update `orgs.md` and `glossary.md` with the second kind of suspension.

## Tests

Integration tests: suspend from `active` and from `suspended`; a domain that
fails, is released, and is re-claimed while the Org is suspended; reinstatement
for each domain state; sign-in with a right and a wrong password; the Org page,
search, and Listings; withdraw.

## Checks

`make sqlc`, `make sql-check`, `make test-go`, `make test-go-static`,
`make test-go-lint`, `make fmt`.

## Acceptance

- No worker moves an Org out of `admin_suspended`.

## Carried over

From T01: Orgs `login` declares `org-admin-suspended`
(`orgsproblem.AdminSuspendedError`, `AdminSuspendedDetails`).

From T02: `admin_suspended` is in `org_state`. Its row may keep the
`suspended_at` of an earlier domain suspension. No query was changed for the new
value.

From T09: add the Org effect to `accountEffects` in
`internal/moderation/decide.go` (`hub_users.go` is the model: lock the account,
change it in a second statement, version from the database clock, one event per
stored `country_shard`). `SuspendAccount` and `ReinstateAccount` handlers and
routes exist. `ListRecoverableFederationCommands` skips a disabled Hub user's
pending commands except `hub-withdraw`; add the `org_user` clause for a
suspended Org there. A test that reads the outbox must be in a package that
names `TENANT_DATABASE_URL`, so `make test-go` runs it alone. The stored country
table is empty in test databases unless a test inserts a row.
