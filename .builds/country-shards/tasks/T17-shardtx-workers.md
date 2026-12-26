# T17 Workers: Use one transaction for each country_shard

## Requirements

CS-WRT-005, CS-WRT-003.

## Guides

`country-shards.md`, `go.md`, `database.md`, `backend.md`

## Exemplars

`facts/writes-workers-keys.md` section 4 lists each job.

## Steps

1. Add one helper that takes the due numbers and runs a function in a `shardtx` transaction for each, collects errors, and continues.
2. For each batch job, add a cheap read of the distinct numbers with due rows, and filter the batch on `country_shard_id`. For a claim of one item, read the number of the candidate first, then claim within it.
3. Bound the work of one run. Rotate the start so a busy number does not starve the others.
4. `prune-idempotency` and system audits (`drop-expired-partitions`, admin pruning) use 0 where the row does. `deliver-federation-events` claims in one transaction for each sender number, joins the claimed events of all numbers into one call for each destination tenant, then completes them in one transaction for each sender number.
5. Add an index with the number only where a due-row scan needs one.

## Tests

- For each family of batch jobs: due rows in two numbers are both handled, one transaction and one audit event each; an error in one number leaves the other done.
- Events of two sender numbers for one tenant go in one relay call.

## Checks

BRIEF "Common rules".

## Acceptance

- The analyzer's list of unconverted packages is empty and removed.

## Carried over

From T12: remove `internal/workers` from `internal/namedshard`.
`PruneExpiredIdempotency` already deletes by number as well as key.
From T15: `deliver-federation-events` already claims, completes, retries, and
fails per sender number (`Deliverer.claim`, `ListDueFederationOutboxShards`).
Signup completion and domain verification `Recover` and `CheckDue` paths are
also converted; their due-row lists are not filtered by number.
`shardtx.Statement` commits one query for a number.
