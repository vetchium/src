# T18 Signup: Carry the data country from the first request

## Requirements

CS-SGN-002, CS-SGN-003, CS-WRT-002.

## Guides

`country-shards.md`, `hub-signup.md`, `orgs.md`, `typespec.md`, `playwright.md`, `federation.md`

## Exemplars

`facts/signup-signin.md` sections 2 and 3.

## Steps

1. Contracts: Hub `resident_country` of the request becomes `data_country`; Org request gains it and completion loses `org_country`. New problem `signup-country-not-available`. Hub `resident_country` and Org `country` start with it (CS-GEN-003).
2. Signup tables store `data_country`; their rows use the number of (country, own tenant). Refuse a country that the tenant does not hold.
3. A repeat with another country: end the old request in its own transaction, then create the new one, by CS-SGN-003. The handler needs a `//vetchium:multiple-commits` reason. A crash between the two leaves no live old request and a repeat works. The upsert's `WHERE` also requires the same `country_shard_id`. The query returns `other_country` when the active, unconsumed row has another number. The handler then ends that row in a transaction with its number and tries once more. A second `other_country` answers the normal 202 with no email. Do the same for Org signup. Change `database.md` "Writes and transactions": a handler may also commit once for each `country_shard` when one request must change rows of two numbers; the reason names both.
4. Portals: smallest change that keeps today's signup screens working; T25 and T27 redesign them.
5. Remove `TEMPORARY(T18)`: without a named number the default is NULL and the insert fails. Fix every writer this finds. `Accounts.Number` reads local accounts from `hub_users` and `orgs`. Go fixtures use two numbers.

## Tests

- A write of an account row without a number fails.
- A tenant refuses a country that it does not hold, Hub and Org.
- A repeat with the same and with another country; a Hub repeat after completion started; two parallel requests with two countries.

## Checks

BRIEF "Common rules".

## Acceptance

- `git grep "TEMPORARY(T18)"` finds nothing.

## Carried over
From T04: admission already checks the table (Hub: `AllowsHubSignup` at request and completion; Org: `Holds` in the complete-signup handler) and answers `signup-unavailable`. Playwright `DEFAULT_COUNTRY` is in `lib/hub-signup.ts`; `lib/orgs-api.ts` `signupOrg` uses it.
From T07: `countryshards.Accounts` reads only `account_country_shards`; add the local accounts tables to `Number`. There is no separate lookup method: `directoryclient.Client.ResolvePrincipal` consults the stored number first and stores the directory's answer for another tenant's account.

From T11: when the fallback to 1 goes, the application-role writes in
`db/check-migrations.sh` (`check_tenant_audit`, `check_tenant_outbox`) must
name a number. `drop_expired_partitions` already writes 0, and the move of a
delivered event to `federation_outbox_history` already copies the number.
From T12: the Hub and Org signup requests name
`handlerauth.SignupCountryShard` (`TEMPORARY(T18)`, value 1).
From T17: the workers name every number; fixtures that write through the
application role without one now fail, such as the direct query calls in
`backend/internal/db/*_integration_test.go`. A sqlc params literal without
`CountryShardID` compiles and filters on 0, so it matches nothing.
