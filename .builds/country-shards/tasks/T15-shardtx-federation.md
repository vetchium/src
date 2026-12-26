# T15 Federation: Open tenant transactions by country_shard

## Requirements

CS-WRT-001, CS-WRT-002.

## Guides

`country-shards.md`, `federation.md`, `go.md`, `database.md`, `hub-signup.md`

## Exemplars

`facts/federation.md` section 3; `facts/writes-workers-keys.md` section 1.

## Steps

1. Sender transactions name the initiator's number; receivers and executors name the number of the local account that the message is for.
2. Until T32, a command or an event between two local accounts stays in one transaction and calls `use_country_shard` again before it writes the other account's rows. Mark each place `TEMPORARY(T32)`.
3. Convert `internal/federation/commands` and `events`, the mesh handlers, both signup completion services, the email change service, and domain verification.
4. `hub-timeline-post-added` has no destination account. Its receiver reads the distinct `country_shard_id` of the author's local readers. For each one it calls `use_country_shard` and runs the insert filtered on `c.country_shard_id`. Do the same for the repeat query. Mark both `TEMPORARY(T22)`.

## Tests

- A timeline event for readers of two numbers reaches both.
- A command and an event between two local accounts: every row has the number of the account that owns it.

## Checks

BRIEF "Common rules".

## Acceptance

- Only `internal/workers` and the packages of T16 remain in the analyzer's list.

## Carried over

From T12: `internal/namedshard` lists the packages still to convert, with the
task beside each entry; remove this task's entries. A package function named
`Begin` is not reported at its call. The mesh handlers have no entry because
they begin and write nothing themselves, so search them by hand.

From T14: the analyzer list has no handlers/orgs or handlers/admin entry left.
`internal/orgs/domainverification` and `internal/orgs/signupcompletion` are
still listed for this task.
