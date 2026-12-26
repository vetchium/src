# T10 Backend: Open tenant transactions by country_shard in hub-api

## Requirements

CS-WRT-001, CS-WRT-002.

## Guides

`country-shards.md`, `go.md`, `backend.md`, `database.md`

## Exemplars

`facts/writes-workers-keys.md` sections 1 and 2; `backend/internal/singlecommit` for the analyzer.

## Steps

1. Add `backend/internal/shardtx`: `Begin(ctx, db, number)` and `Run(ctx, db, number, func(pgx.Tx) error)`. The begin and `use_country_shard` go in one round trip (pgx batch or `BeginTxOptions.BeginQuery`).
2. `AuthenticateHubSession` returns the number; `HubIdentity.CountryShardID`.
3. `idempotency.Request` and `RunIdempotent` take the number, and the ledger row gets it. For a flow that learns the account inside the work (sign-in challenge, reset token, email token), look the account up by the token before `Run`; no match gives 0. A replay finds a row whatever its number is.
4. Convert every write of `backend/handlers/hub`, `handlerauth`, and `internal/hub` handlers: each pool-bound write moves into a transaction. Keep one commit for each request.
5. Add the analyzer `namedshard` for CS-WRT-001, run it in `make test-go-static`, with a list of packages not yet converted. T11 to T13 empty the list.

## Tests

- Analyzer tests.
- For known and unknown accounts, password reset gives the same status and body, and its ledger row has the account's number or 0.
- Sign-in, TOTP, and reset replays return the stored response.

## Checks

BRIEF "Common rules".

## Acceptance

- `backend/handlers/hub` and `internal/hub` are not in the analyzer's list.

## Carried over
