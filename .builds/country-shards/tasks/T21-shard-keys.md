# T21 Credentials: Encrypt stored secrets with one key for each country_shard

## Requirements

CS-KEY-001, CS-KEY-002.

## Guides

`country-shards.md`, `backend.md`, `go.md`, `database.md`

## Exemplars

`facts/writes-workers-keys.md` section 5; `backend/internal/credentials/credentials.go`; `internal/{admin,hub,orgs}/auth/security.go`.

## Steps

1. Add owned table `country_shard_keys` (portal, encrypted key, number). Bind portal and number as additional authenticated data.
2. Add a keyring: at start and after each table refresh, create the missing keys of held numbers (`ON CONFLICT DO NOTHING`, then read), audited, one transaction for each number. Load on demand when a process sees a number without a key.
3. Each encrypt and decrypt of the purposes in CS-KEY-001 takes the number of the row. Remove the tenant id from no derivation that CS-KEY-002 keeps. An idempotent replay decrypts with the key of the stored row's number.
4. Update the profiling seeder and any fixture that writes ciphertext.

## Tests

- A row of one number does not decrypt with the key of another.
- Two processes that start together agree on one key.
- A key copied to another tenant and encrypted again there reads the copied rows.

## Checks

BRIEF "Common rules".

## Acceptance

- No per-account ciphertext uses a key that includes the tenant id.

## Carried over

- From T20: each CI tenant now has accounts of two data countries. `signup` and `signupOrg` in `playwright/lib/` choose one of them and return it as `dataCountry`; a spec that depends on a number or country must use it, not `DEFAULT_COUNTRY` or `countryShardID(tenant)`.
