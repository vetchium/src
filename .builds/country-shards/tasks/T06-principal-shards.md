# T06 Directory: Store the country_shard of each account

## Requirements

CS-DIR-002, CS-DIR-003, CS-DIR-004.

## Guides

`country-shards.md`, `federation.md`, `hub-signup.md`, `orgs.md`, `typespec.md`, `database.md`

## Exemplars

`facts/federation.md` sections 1 and 2.

## Steps

1. Replace `home_tenant_id` and `routing_version` in both principals tables with `country_shard_id` referencing `country_shards`. An account never changes its number: the transition triggers refuse it. Remove handover code from the triggers.
2. Reserve operations take `country_shard_id`. Refuse one that is not in the caller's tenant (`directory-caller-tenant-mismatch`). Every other command checks through the join.
3. Answers carry `country_shard_id` and `country_shard_version` by CS-DIR-003. `global_command_ledger` stores the caller's `country_shard_id`, and a replay compares it. Before the ledger, `runCommand` reads the account's number (for a reserve, the number in the request). An unknown account, an unknown number, or a number outside the caller's tenant returns the problem and writes no ledger row, so a stored refusal never reaches the right tenant. The ledger column is NOT NULL and references `country_shards`. A replay compares operation, number, and digest.
4. Until T07 a consumer needs the tenant: resolve it inside `directoryclient` with a per-process copy from `list-country-shards`, loaded on first use and again on an unknown number or a higher version. T07 replaces this copy.
5. Until T18, signup sends the number of (country of the request, own tenant).

## Tests

- Directory integration tests for each command: right tenant, wrong tenant, unknown number, and a replay after the `country_shard` moved to another tenant.
- Playwright `global-directory`, `hub-global-email`, `mesh`, `orgs-domain`.

## Checks

BRIEF "Common rules".

## Acceptance

- `git grep home_tenant` finds nothing in `db/global-migrations`, `backend/internal/globaldb`, or `typespec/directory`.

## Carried over
