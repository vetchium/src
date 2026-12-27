# T32 Federation: Use one transaction for each number in local commands

## Requirements

CS-MSG-005, CS-WRT-001.

## Guides

`country-shards.md`, `federation.md`, `database.md`, `posts.md`

## Exemplars

`backend/internal/federation/commands/sender.go` (`executeInTx`, the remote path) and `events/deliverer.go`.

## Steps

1. Command, same number: as today, one transaction. Different numbers in one tenant: commit the pending operation with the initiator's number, execute in process with the authority's number, then settle with the initiator's. Use the remote path's states, recovery, and abandon rules; add no second protocol. The `//vetchium:multiple-commits` reason names both numbers.
2. Remove `TEMPORARY(T32)`.

## Tests

- For one command of each family, both numbers local: success, deterministic refusal, a crash after execute and before settle (recovery gives one result), a duplicate click.
- Every transaction has rows of one number: check with a test hook that reads `xmin` of the written rows.

## Checks

BRIEF "Common rules".

## Acceptance

- `git grep "TEMPORARY(T32)"` finds nothing.

## Carried over

From T31: account tables and message payloads hold numbers only.
`hubfollows.User` carries `CountryShardID`, and local commands put it in their
payloads. A stored number becomes a tenant through `Shards.Tenant` when it is
used. `shardtest.Number` is now 103, so that a payload can carry it; a test
that lists holders names it, not 2.
