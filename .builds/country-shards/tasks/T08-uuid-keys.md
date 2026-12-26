# T08 Database: Give the follow log and the count deltas UUIDv7 keys

## Requirements

CS-TBL-005.

## Guides

`country-shards.md`, `database.md`, `posts.md`

## Exemplars

`hub_sessions` uses `DEFAULT uuidv7()`.

## Steps

1. `hub_follow_log.follow_log_id`, `hub_post_count_deltas.delta_id`, and `hub_user_count_deltas.delta_id` become `uuid DEFAULT uuidv7()`; the delta tables get it as primary key.
2. Check each query that orders or cuts by these columns. UUIDv7 does not order rows of one millisecond across sessions: a fan-out or an apply job that relies on strict order must use a rule that stays correct (delete exactly the ids that it summed).
3. Update PST-RPL-014 in `posts.md` and the profiling seeder.

## Tests

- Two concurrent writers and the apply job lose and double-count nothing.

## Checks

BRIEF "Common rules".

## Acceptance

- No `GENERATED ... AS IDENTITY` remains in the tenant schema.

## Carried over
