# T12 Federation: Open tenant transactions by country_shard

## Requirements

CS-WRT-001, CS-WRT-002.

## Guides

`country-shards.md`, `federation.md`, `go.md`, `database.md`, `hub-signup.md`

## Exemplars

`facts/federation.md` section 3; `facts/writes-workers-keys.md` section 1.

## Steps

1. Sender transactions name the initiator's number; receivers and executors name the number of the local account that the message is for.
2. Until T24, a command or an event between two local accounts stays in one transaction and calls `use_country_shard` again before it writes the other account's rows. Mark each place `TEMPORARY(T24)`.
3. Convert mesh handlers, both signup completion services, the email change service, domain verification, `hubfollows`, `hubreplies`, `hubquotes`, `hubrepeats`, `hubapply`, `hubapplications`, `agencyconversations`, `agencycontacts`, `engagements`, and `providerwork`.

## Tests

- For one local command of each family, every written row has the number of the account that owns it.

## Checks

BRIEF "Common rules".

## Acceptance

- Only `internal/workers` remains in the analyzer's list.

## Carried over
