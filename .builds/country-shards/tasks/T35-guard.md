# T35 Database: Refuse a second country_shard in a transaction

## Requirements

CS-WRT-004.

## Guides

`country-shards.md`, `database.md`

## Exemplars

The `audit_required` loop at the end of `db/migrations/00001_init.sql`.

## Steps

1. `use_country_shard` raises when the transaction already named another number.
2. Three `BEFORE ... FOR EACH ROW` triggers on each owned table, installed by a loop: `country_shard_insert` `WHEN (NEW.country_shard_id IS DISTINCT FROM vetchium.current_country_shard_id())`, `country_shard_delete` with `OLD`, and `country_shard_update` with both, joined by `OR`. A correct row then runs no PL/pgSQL. In the two ledgers add `AND NEW.country_shard_id <> 0` (or `OLD`). A change of the number is always refused. The function returns the row for the table owner, as in `require_audit()`, and otherwise raises. On a partitioned table create them only on the parent: attaching a partition copies them, and a partition function that made them first would make the attach fail.
3. `make migration-check` fails on an owned table without the trigger.
4. Measure an insert of 10,000 timeline rows and a normal write with and without the triggers (extend `audit_trigger_cost_test.go`). Record the result in the design, section 15.
5. Update `database.md` "Writes and transactions".

## Tests

- Integration: second number refused; row with another number refused for insert, update, and delete; no number refused; 0 with an account's audit event accepted; the owner role and a replication session (`session_replication_role = replica`) exempt.
- An insert into a partition that `ensure_monthly_partitions` made after the migration is checked.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- `make test` passes.

## Carried over
