# T14 Backend: Open tenant transactions by country_shard in orgs-api and admin-api

## Requirements

CS-WRT-001, CS-WRT-002, CS-WRT-003.

## Guides

`country-shards.md`, `go.md`, `backend.md`, `database.md`, `orgs.md`

## Exemplars

T13's change to `backend/handlers/hub`.

## Steps

1. `AuthenticateOrgSession` returns the Org's number; `OrgIdentity.CountryShardID`.
2. Convert `backend/handlers/orgs`, `internal/orgs`, and the packages that they call.
3. admin-api names 0. Where an admin acts on an account (for example `ReadOrgAIUsageTextForAdmin`), the transaction names the account's number and the idempotency row passes 0.
4. The Admin audit list does not filter on `tenant_id` (CS-TBL-004).

## Tests

- An admin action on an account: ledger row 0, audit event with the account's number.
- The Admin audit list shows an event with another `tenant_id`.

## Checks

BRIEF "Common rules".

## Acceptance

- Both trees are out of the analyzer's list.

## Carried over

From T01: `ChangeOrgPassword` and `ChangeAdminPassword` take no credential lock,
so a session that a sign-in commits during the change survives it. Fix both the
way T01 fixed `backend/handlers/hub/auth/password.go`, with a two-connection
test for each.
From T12: `OrgIdentity.CountryShardID` exists (step 1 is done), and every Org and
Admin `RunIdempotent` call names its number (Admin 0).

From T13: `handlerauth.Statement` and `handlerauth.Exec` run one write query in
a named transaction and keep handler tests that stub `Queries` working.
`handlerauth.WithCredentialLock` takes the number. Signing out reads the number
of the session first (`GetHubSessionShard`).
