# T14 Signup: Carry the data country from the first request

## Requirements

CS-SGN-002, CS-SGN-003, CS-SGN-004, CS-WRT-002, CS-WRT-004.

## Guides

`country-shards.md`, `hub-signup.md`, `orgs.md`, `typespec.md`, `playwright.md`, `federation.md`

## Exemplars

`facts/signup-signin.md` sections 2 and 3.

## Steps

1. Contracts: Hub `resident_country` of the request becomes `data_country`; Org request gains it and completion loses `org_country`. New problem `signup-country-not-available`. Hub `resident_country` and Org `country` start with it (CS-GEN-003).
2. Signup tables store `data_country`; their rows use the number of (country, own tenant). Refuse a country that the tenant does not hold.
3. A repeat with another country: end the old request in its own transaction, then create the new one, by CS-SGN-003. The handler needs a `//vetchium:multiple-commits` reason. A crash between the two leaves no live old request and a repeat works.
4. Links and emails name country and location (CS-SGN-004): `EmailLink(base, path, country, location, token)`, all eight call sites, both portals' link parsers, `dev-seed`, and the Playwright link helper. `hub-account-homed-elsewhere` carries `data_country` and `location`.
5. Portals: smallest change that keeps today's signup screens working; T19 and T20 redesign them.
6. Remove `TEMPORARY(T14)`: without a named number the default is NULL and the insert fails. Fix every writer this finds.
7. Test data: Playwright helpers and `dev-seed` create accounts of at least two countries in each tenant that allows it. Go fixtures use two numbers.

## Tests

- A write of an account row without a number fails.
- A tenant refuses a country that it does not hold, Hub and Org.
- A repeat with the same and with another country; a Hub repeat after completion started.
- An existing account's email names its country and location in all locales.

## Checks

BRIEF "Common rules".

## Acceptance

- `git grep "TEMPORARY(T14)"` finds nothing.

## Carried over
