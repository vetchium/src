# T12 Backend: Add transactions that name a country_shard

## Requirements

CS-WRT-001, CS-WRT-002.

## Guides

`country-shards.md`, `go.md`, `backend.md`, `database.md`

## Exemplars

`facts/writes-workers-keys.md` sections 1 and 2; `backend/internal/singlecommit` for the analyzer.

## Steps

1. Add `backend/internal/shardtx`: `Begin(ctx, db, number)` and `Run(ctx, db, number, func(pgx.Tx) error)`. Use `BeginTx(ctx, pgx.TxOptions{BeginQuery: "BEGIN; SELECT vetchium.use_country_shard(<n>)"})` with `n` formatted by `strconv` from the integer type, so naming costs no round trip. This is the one SQL text outside sqlc; say so in `database.md`. Verify that a failure of the second statement leaves no open transaction on the pooled connection.
2. `AuthenticateHubSession` returns the number; `HubIdentity.CountryShardID`.
3. `idempotency.Request` and `RunIdempotent` take the number, and the ledger row gets it. For a flow that learns the account inside the work (sign-in challenge, reset token, email token), look the account up by the token before `Run`; no match gives 0. A replay finds a row whatever its number is. `GetIdempotency` ignores the number and returns it. `DeleteExpiredIdempotency`, `CompleteIdempotency`, and `DeleteIdempotency` filter on the number of the row that this request writes; an expired row with another number stays for `prune-idempotency`. The primary key no longer keeps (operation, binding, key) unique, so `LockIdempotency` does.
4. Add the analyzer `namedshard` for CS-WRT-001, run it in `make test-go-static`, with a list of packages not yet converted. The next four tasks empty the list.

## Tests

- Analyzer tests.
- An expired row with an account's number, then the same key with 0.
- For known and unknown accounts, password reset gives the same status and body, and its ledger row has the account's number or 0.
- Sign-in, TOTP, and reset replays return the stored response.

## Checks

BRIEF "Common rules".

## Acceptance

- All three portals pass a number to `RunIdempotent`.

## Carried over
