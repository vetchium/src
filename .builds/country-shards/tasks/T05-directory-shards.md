# T05 Directory: Add country_shards and the operator commands

## Requirements

CS-GEN-001, CS-GEN-002, CS-TAB-003, CS-DIR-001.

## Guides

`country-shards.md`, `federation.md`, `mesh-topology.md`, `database.md`, `typespec.md`, `builds.md`

## Exemplars

`backend/cmd/global-coordinator`; `backend/internal/globaldirectory/service.go`; `typespec/directory/directory.tsp`; the `resolve-principal` operation as the pattern for a read with a relay twin.

## Steps

1. Add `vetchium.country_shards` to the global schema by CS-DIR-001: identity starting at 101, `data_country`, `tenant_id`, `version`, timestamps, unique (country, tenant), and a trigger that refuses delete, a changed number or country, and a tenant change without version + 1.
2. Add `global-coordinator country-shards apply|check -table <file>` by CS-TAB-003, one audit event for each new row. The event names the row's tenant in `actor_tenant_id` and has `"actor": "operator"` in the payload. `apply` inserts in file order.
3. Add the read `list-country-shards` to the contract, the coordinator, the mesh relay, and `directoryclient`.
4. Run `apply` and `check` as one-shot steps after the global migration in `docker-compose.json`, `docker-compose-ci.json`, staging, and profiling, and `check` in the production deploy. Add `make country-shards-apply` and `country-shards-check` for production, and the runbook text.

## Tests

- Integration tests: second row for a country in a tenant refused; `apply` twice adds nothing; numbers never reused after a rollback; `check` finds a missing and an extra pair.
- Playwright `global-directory.spec.ts`: the list operation over the relay; no portal ingress reaches it.

## Checks

BRIEF "Common rules".

## Acceptance

- A fresh CI stack has one row for each (country, tenant) pair of its table.

## Carried over
From T04: table loader is `backend/internal/countrytable` (`Load`, `Tenants`, `Countries`, ordered). CI has `CA` in usa1 and sgp and `NP` in ind1. `deploy/profiling` has its own table (deu, sgp).
