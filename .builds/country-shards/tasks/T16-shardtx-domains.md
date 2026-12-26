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
From T15: the executor names the authority's number before a handler and
again after it; the event receiver does the same with the destination's. A
handler that writes another account's rows names that number itself, and its
`events.Enqueue` needs the number of the account that the event reports on.
The `Prepare` and `Settle` hooks run under the initiator's number. To prove
the packages, use scratch databases where `current_country_shard_id()` raises
for `vetchium_app`; also a row trigger that compares each row's number with the
setting finds a missed switch. `fixture.inTx` of hubfollows names 1.
