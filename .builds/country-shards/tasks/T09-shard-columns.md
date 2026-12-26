# T09 Database: Add country_shard_id to owned tables and their keys

## Requirements

CS-TBL-001, CS-TBL-002, CS-TBL-003.

## Guides

`country-shards.md`, `database.md`

## Exemplars

`facts/writes-workers-keys.md` section 7; design section 7 "Tenant database".

## Steps

1. Add `vetchium.use_country_shard(integer)` (transaction-local setting `vetchium.country_shard_id`) and `vetchium.current_country_shard_id()` (stable). TEMPORARY until T14: with no setting the function returns 1. Mark it `-- TEMPORARY(T14)`.
2. Add the column to each table of CS-TBL-001, last in the primary key and in every foreign key between these tables. Script the edit, then read the whole diff. Keep a unique index without the number where a value must stay unique alone.
3. Constraint: `> 0`, but `>= 0` in `idempotency_ledger` and `audit_events`. Cover the partitioned tables and both partition functions.
4. Extend each `ON CONFLICT` target of the facts file. Joins keep working on the old columns; add the number to a join only where an index needs it.
5. `make migration-check`: fail on a table that neither has the column nor is in the list of tables without it, on a primary key of an owned table that does not end in it, and on a foreign key between owned tables that omits it.
6. Explain plans: compare the hot queries (sign-in, timeline, post page, application lists, outbox claim) before and after on seeded data. No new sequential scan.

## Tests

- Integration: a child row with another number than its parent is refused; 0 is refused outside the two ledgers.
- All existing tests pass unchanged except direct inserts.

## Checks

BRIEF "Common rules".

## Acceptance

- Count of tables with the column equals the design's 111 plus new owned tables; explain any difference in Notes and correct the design document.

## Carried over
