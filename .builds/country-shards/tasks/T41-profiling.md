# T41 Profiling: Seed country shards and measure the write check

## Requirements

CS-WRT-004, design section 11.

## Guides

`country-shards.md`, `profiling.md`

## Exemplars

`backend/cmd/profiling-seed`; `deploy/profiling`.

## Steps

1. Seed at least two numbers for each tenant, with valid keys, numbers of remote accounts, and `country-shards apply`.
2. Add k6 load for the four scenarios of `docs/query-locking.md` section 5 where the present workloads do not cover them, for the sign-in lookup, and for an Opening search over tenants.
3. Run the smallest sizing once if this machine can. Record the results and the machine in both documents. If it cannot run, record that as not measured.

## Tests

- `make profiling-k6-check`; the seeder's Go tests.

## Checks

BRIEF "Common rules".

## Acceptance

- Every number in the documents comes from a run.

## Carried over

From T35:

- The triggers cost 1.2% on an insert of 10,000 timeline rows (design section
  15, `TestCountryShardTriggerCost`). The seeder writes in `shardtx.Run` with
  one number each; a second number in one transaction is now refused.
