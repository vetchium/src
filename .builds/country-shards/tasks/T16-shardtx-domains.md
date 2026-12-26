# T16 Backend: Name the country_shard in the shared domain packages

## Requirements

CS-WRT-001, CS-WRT-002.

## Guides

`country-shards.md`, `federation.md`, `go.md`, `database.md`

## Exemplars

T15's commit.

## Steps

1. Convert `hubfollows`, `hubreplies`, `hubquotes`, `hubrepeats`, `hubapply`, `hubapplications`, `agencyconversations`, `agencycontacts`, `engagements`, and `providerwork`, with the packages beside them that write (`huboffer`, `hubinterview`, `hubconsent`, `hubwithdraw`).
2. Where one transaction writes the rows of two local accounts, call `use_country_shard` before each account's rows, marked `TEMPORARY(T32)` or `TEMPORARY(T33)`.

## Tests

- For one command and one event of each package, every written row has the number of the account that owns it.

## Checks

BRIEF "Common rules".

## Acceptance

- Only `internal/workers` remains in the analyzer's list.

## Carried over

From T12: `go tool namedshard` cannot check this task. These packages write
through the caller's `Queries`, so they have no entry in its list. Find every
place for `use_country_shard` by search and by the tests of this task.
