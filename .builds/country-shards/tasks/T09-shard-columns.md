# T09 Database: Add country_shard_id to the Hub tables and their keys

## Requirements

CS-TBL-001, CS-TBL-002, CS-TBL-003.

## Guides

`country-shards.md`, `database.md`

## Exemplars

`facts/writes-workers-keys.md` section 7; design section 7 "Tenant database".

## Steps

1. Add `vetchium.use_country_shard(integer)` (transaction-local setting `vetchium.country_shard_id`) and `vetchium.current_country_shard_id()`: `STABLE`, `SELECT NULLIF(pg_catalog.current_setting('vetchium.country_shard_id', true), '')::integer`. On a pooled connection the setting is `''` after the transaction, not NULL. Until T18 wrap it in `COALESCE(..., 1)`, marked `-- TEMPORARY(T18)`.
2. Add the column to `hub_users`, every table that references it, `federation_operations` (`hub_account_email_changes` references it), last in the primary key and in every foreign key between owned tables. Script the edit, then read the whole diff. Keep a unique index without the number where a value must stay unique alone. A foreign key with `ON DELETE SET NULL` names the column that it clears: `ON DELETE SET NULL (<column>)`, or PostgreSQL clears the number too. The column has no foreign key to `vetchium.country_shards`: that table is a copy.
3. Constraint `> 0`. Extend the `ON CONFLICT` targets of the Hub tables in the facts file. Joins keep working on the old columns; add the number to a join only where an index needs it.

## Tests

- One connection commits a transaction that names 101; a later insert without a number gets 1 (after T18: a not-null violation, not a cast error).
- A child row with another number than its parent is refused.
- Delete a row that a `SET NULL` key references.
- All existing tests pass unchanged except direct inserts.

## Checks

BRIEF "Common rules".

## Acceptance

- Every Hub table of CS-TBL-001 has the column in its key.

## Carried over
