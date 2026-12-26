# T24 Federation: Use one transaction for each number between local accounts

## Requirements

CS-MSG-005, CS-WRT-001.

## Guides

`country-shards.md`, `federation.md`, `database.md`, `posts.md`

## Exemplars

`backend/internal/federation/commands/sender.go` (`executeInTx`, the remote path) and `events/deliverer.go`.

## Steps

1. Command, same number: as today, one transaction. Different numbers in one tenant: commit the pending operation with the initiator's number, execute in process with the authority's number, then settle with the initiator's. Use the remote path's states, recovery, and abandon rules; add no second protocol.
2. Event: apply with the destination's number, then move the outbox row with the sender's number.
3. Check direct local reads and shortcuts that write a second account (follow, reply, apply, messages, engagements). Remove `TEMPORARY(T24)`.

## Tests

- For one command of each family, both numbers local: success, deterministic refusal, a crash after execute and before settle (recovery gives one result), a duplicate click.
- Every transaction has rows of one number: check with a test hook that reads `xmin` of the written rows.

## Checks

BRIEF "Common rules".

## Acceptance

- `git grep "TEMPORARY("` finds nothing.

## Carried over
