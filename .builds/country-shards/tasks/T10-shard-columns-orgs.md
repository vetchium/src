# T10 Database: Add country_shard_id to the Org tables and their keys

## Requirements

CS-TBL-001, CS-TBL-003.

## Guides

`country-shards.md`, `database.md`

## Exemplars

T09's commit; about 20 `SET NULL` keys are here (`grep -n "ON DELETE SET NULL" db/migrations/00001_init.sql`).

## Steps

1. Do for `orgs` and every table that references it, directly or through another table, and `org_conversations`, what T09 did for Hub tables, with the same rules for `SET NULL`, unique indexes, and `ON CONFLICT`.
2. Check `cancel_upcoming_interviews`, `end_pending_consents`, `end_provider_access`, and the other SQL functions that write.

## Tests

- Delete an `org_users` row and an `org_opening_stages` row that others reference.
- A child row with another number is refused.

## Checks

BRIEF "Common rules".

## Acceptance

- Every Org table of CS-TBL-001 has the column in its key.

## Carried over

From T09: direct inserts with `ON CONFLICT` outside `db/queries` (Playwright
specs, Go tests) need the number too; `rg "ON CONFLICT"` finds them, and only
`make test-go` and Playwright fail on them. A query that lists every column of
a changed table must add `country_shard_id` to its SELECT and RETURNING lists,
never to an INSERT list.
