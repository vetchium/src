# T07 Tenants: Keep a copy of country_shards and of looked-up accounts

## Requirements

CS-CPY-001, CS-CPY-002, CS-CPY-003, CS-GEN-004.

## Guides

`country-shards.md`, `federation.md`, `database.md`, `backend.md`

## Exemplars

`backend/internal/directoryclient/client.go`; worker job registration in `backend/internal/workers/workers.go`; `vetchium.require_audit()`.

## Steps

1. Add `country_shards` and `account_country_shards` to the tenant schema. Refreshing the first writes one audit event when a row changed. The second is a cache of directory answers: exempt it in `require_audit()` and say so in `database.md`.
2. Add `backend/internal/countryshards`: `ID`; `Table` (in memory, safe for concurrent use) with `Tenant(id)`, `Held()`, `ForCountry(country)`, `Info(id)`, `Refresh(ctx)`, and `Observe(id, version)`; and `Accounts` with `Number(ctx, did)`, which reads the local accounts tables, then `account_country_shards`, then the directory, and stores the answer. Until T18, `Number` asks the directory for a local account too and does not store that answer: local rows have no valid number yet. Mark it `TEMPORARY(T18)`.
3. hub-api, orgs-api, mesh-api, and workers load the stored copy at start, then refresh. With no stored copy and no directory it retries and `/healthz` fails. Concurrent refreshes are one call. The workers refresh on `countryShards.refreshTimer` (`5m`); the other processes reload the stored copy on the same timer. admin-api and mcp-server do not load the table: an admin transaction takes the number from the account's row.
4. Remove the temporary copy of T06. Delete an entry in the `hub-account-deleted` handler.
5. CI: `ind1` cannot reach the coordinator. Add the one-shot service `country-shards-copy-ind1` to `docker-compose-ci.json` (the PostgreSQL image, on `global_backend` and `ind1_backend`): after `country-shards apply` and the `ind1` migration it copies `country_shards` with `psql` `COPY`. The `ind1` services depend on it. Document it in `playwright.md` and `mesh-topology.md`. `ind1` still has no path to the coordinator.

## Tests

- Unit: stale version, unknown number, refresh failure keeps the old table, one flight.
- Integration: a restart with a stored copy and no directory; an account entry survives a restart and is deleted with the account.
- CI: `ind1` serves what CS-CPY-003 allows without the coordinator.
- A number in a message or in a peer's answer never creates an `account_country_shards` row.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- Reads of a known remote account make no directory call.
- `make test` passes.

## Carried over
From T06: `backend/internal/directoryclient/routes.go` holds the per-process copy (`shardCache`, `tenantOf`, `CountryShardID`) that this task replaces, and the `*Route`, `HubPrincipal`, and `OrgPrincipal` types that add `HomeTenantID` to directory answers. Tests of directory callers use `directoryclient/directorytest`. A refused command (unknown or foreign number) writes no ledger row. CI `ind1` cannot reach the coordinator.
