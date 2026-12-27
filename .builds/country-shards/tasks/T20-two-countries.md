# T20 Playwright: Use two countries in each tenant

## Requirements

Design section 13 step 2, CS-WRT-002.

## Guides

`country-shards.md`, `playwright.md`, `database.md`

## Exemplars

`playwright/lib/hub-signup.ts`, `orgs-api.ts` `signupOrg`; `backend/cmd/dev-seed`.

## Steps

1. The signup helpers alternate between two countries of a tenant for each new account, in a fixed way that a failure report shows. Specs that need one country name it.
2. `dev-seed` creates accounts of two countries in each tenant that allows signup. README and the printed account list show the data country.
3. Fix what this finds.

## Tests

- The full suite.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- `make test` passes.

## Carried over

From T18: `make test` stops at `video-demos-check-ready`: `video-demos/setup.ts`
still sends no `data_country` and sends `org_country`. It must not be changed.
Run the steps of `make test` one by one, `test-static-ready` with `make -k`.

From T19: `linkPlace` in `playwright/lib/portals.ts` defaults to one country
for each tenant. A spec that compares a whole emailed link must pass the
account's data country.
