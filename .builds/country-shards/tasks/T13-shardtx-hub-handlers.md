# T13 Backend: Name the country_shard of every write in hub-api

## Requirements

CS-WRT-001, CS-WRT-002.

## Guides

`country-shards.md`, `go.md`, `backend.md`, `database.md`

## Exemplars

T12's commit; `facts/writes-workers-keys.md` section 1.

## Steps

1. Convert every write of `backend/handlers/hub`, `backend/internal/handlerauth`, and `backend/internal/hub` (but not its signup completion and email change services): each pool-bound write moves into a `shardtx` transaction with the number of the session's account.
2. Keep one commit for each request.
3. Handlers that reach a package of T15 or T16 pass the number on where its signature allows; leave the rest to that task.

## Tests

- For one write of each handler package, the row and its audit event have the account's number.

## Checks

BRIEF "Common rules".

## Acceptance

- `backend/handlers/hub` and `backend/internal/handlerauth` are not in the analyzer's list.

## Carried over

From T12: `RunIdempotent` already names the number for every caller, and
`HubLoginRow`/session identities carry it. `handlerauth.WithCredentialLock`
still begins an unnamed transaction.
