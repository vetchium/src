# T40 Tests: Copy one country to an empty tenant

## Requirements

Design section 13 step 7, R4, CS-TBL-001.

## Guides

`country-shards.md`, `database.md`, `object-storage.md`, `playwright.md`

## Exemplars

Design sections 10 and 15; `db/with-scratch-databases.sh`; `playwright/lib/ci-stack.ts`.

## Steps

1. After the Playwright suites, or as a spec with its own accounts: take one country of a tenant that holds two, both with files, TOTP, applications, posts, messages, and pending outbox rows.
2. Create an empty migrated tenant database. Copy with PostgreSQL logical replication and a row filter on `country_shard_id` for every owned table, found from the catalog, not from a list. Copy the files that the rows of the object tables name to an empty bucket. Encrypt the `country_shard_keys` rows again for the new tenant. Create the publication with `publish_via_partition_root = true`; PostgreSQL refuses a row filter on a partitioned table without it. The empty database is in the same server, so create the slot first and use `CREATE SUBSCRIPTION ... WITH (create_slot = false, slot_name = ...)`; otherwise the command waits forever. Check first that logical decoding is available in the CI database. Drop the subscription, slot, and publication also when the test fails.
3. Compare counts and checksums for each table, and the bytes of each file. Check that no row of another number arrived, that a TOTP secret decrypts, and that all foreign keys hold. Apply does not check foreign keys: test each one with an anti-join from the catalog.
4. Keep helpers in the test tree. This is not a migration tool.

## Tests

- The test fails when a table lacks the number in its key, and when a file is missing (show both once by a temporary break, and record it in Notes).

## Checks

BRIEF "Common rules".

## Acceptance

- Runs in `make test`.

## Carried over

From T35:

- A transaction names one country_shard, and triggers refuse a row of another.
  A copy tool that runs as the table owner is exempt; a test of it with
  `SET ROLE vetchium_app` is not.
