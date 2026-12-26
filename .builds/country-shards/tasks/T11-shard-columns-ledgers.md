# T11 Database: Add country_shard_id to ledgers, outboxes, and signup tables

## Requirements

CS-TBL-001, CS-TBL-002, CS-TBL-003.

## Guides

`country-shards.md`, `database.md`, `federation.md`

## Exemplars

T09's commit; `vetchium.ensure_monthly_partitions` and `drop_expired_partitions`.

## Steps

1. Add the column to the shared ledgers, outboxes, signup tables, count deltas, and `audit_events`. `idempotency_ledger` and `audit_events` accept 0. Cover the partitioned tables, their default partitions, and both partition functions.
2. `make migration-check`: fail on a table that neither has the column nor is in the list of tables without it, on a primary key of an owned table that does not end in it, and on a foreign key between owned tables that omits it. Also fail when a `SET NULL` key would clear `country_shard_id`.
3. Explain plans: compare the hot queries (sign-in, timeline, post page, application lists, outbox claim) before and after on seeded data. No new sequential scan.
4. Count the tables with the column. The design says 111, plus new owned tables. Explain any difference in Notes and correct the design document.

## Tests

- 0 is refused outside the two ledgers.
- A partition that `ensure_monthly_partitions` made after the migration has the column, the key, and the constraint.
- `migration-check` fails for each broken case (test it once by hand and record it in Notes).

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- `make test` passes.

## Carried over
