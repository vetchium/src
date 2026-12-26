# T07 Tenants: Keep a copy of country_shards and of looked-up accounts

## Requirements

CS-CPY-001, CS-CPY-002, CS-CPY-003, CS-GEN-004.

## Guides

`country-shards.md`, `federation.md`, `database.md`, `backend.md`

## Exemplars

`backend/internal/directoryclient/client.go`; worker job registration in `backend/internal/workers/workers.go`; `vetchium.require_audit()`.

## Steps

1. Add `country_shards` and `account_country_shards` to the tenant schema. Refreshing the first writes one audit event when a row changed. The second is a cache of directory answers: exempt it in `require_audit()` and say so in `database.md`.
2. Add `backend/internal/countryshards`: `ID`; `Table` (in memory, safe for concurrent use) with `Tenant(id)`, `Held()`, `ForCountry(country)`, `Info(id)`, `Refresh(ctx)`, and `Observe(id, version)`; and `Accounts` with `Number(ctx, did)`, which reads the local accounts tables, then `account_country_shards`, then the directory, and stores the answer.
3. Every tenant binary loads the stored copy at start, then refreshes. With no stored copy and no directory it retries and `/healthz` fails. Concurrent refreshes are one call. The workers refresh on `countryShards.refreshTimer` (`5m`); the other processes reload the stored copy on the same timer.
4. Remove the temporary copy of T06. Delete an entry in the `hub-account-deleted` handler.

## Tests

- Unit: stale version, unknown number, refresh failure keeps the old table, one flight.
- Integration: a restart with a stored copy and no directory; an account entry survives a restart and is deleted with the account.
- CI: `ind1`, which cannot reach the coordinator, serves what CS-CPY-003 allows. Decide how its first copy arrives in CI and document it in `playwright.md`.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- Reads of a known remote account make no directory call.
- `make test` passes.

## Carried over
