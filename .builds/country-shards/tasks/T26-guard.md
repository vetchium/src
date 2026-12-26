# T26 Database: Refuse a second country_shard in a transaction

## Requirements

CS-WRT-004.

## Guides

`country-shards.md`, `database.md`

## Exemplars

The `audit_required` loop at the end of `db/migrations/00001_init.sql`.

## Steps

1. `use_country_shard` raises when the transaction already named another number.
2. Row triggers `BEFORE INSERT OR UPDATE OR DELETE` on every owned table, installed by a loop, with the comparison in the `WHEN` clause so a correct row runs no PL/pgSQL. 0 passes in the two ledgers. The table owner is exempt, as in `require_audit()`. Partitions get them from the parent, and from both partition functions.
3. `make migration-check` fails on an owned table without the trigger.
4. Measure an insert of 10,000 timeline rows and a normal write with and without the triggers (extend `audit_trigger_cost_test.go`). Record the result in the design, section 15.
5. Update `database.md` "Writes and transactions".

## Tests

- Integration: second number refused; row with another number refused for insert, update, and delete; no number refused; 0 with an account's audit event accepted; the owner role and a replication session (`session_replication_role = replica`) exempt.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- `make test` passes.

## Carried over
