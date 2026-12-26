# T33 Federation: Use one transaction for each number in local events

## Requirements

CS-MSG-005, CS-WRT-001.

## Guides

`country-shards.md`, `federation.md`, `database.md`, `posts.md`

## Exemplars

`backend/internal/federation/events/deliverer.go`; T32's commit.

## Steps

1. Event: apply with the destination's number, then move the outbox row with the sender's number. The inbox receipt makes a repeat after a crash between the two a no-op.
2. Check direct local reads and shortcuts that write a second account (follow, reply, apply, messages, engagements). Remove `TEMPORARY(T33)`.

## Tests

- Same and different numbers in one tenant; a crash between apply and completion applies once; one failing event does not block others.

## Checks

BRIEF "Common rules".

## Acceptance

- `git grep "TEMPORARY("` finds nothing.

## Carried over
