# T28 Playwright: Cover signup and sign-in across tenants

## Requirements

CS-SGN-001 to CS-SGN-004, CS-LOG-001 to CS-LOG-006.

## Guides

`country-shards.md`, `playwright.md`, `ux.md`

## Exemplars

The journey tests named in `playwright.md`.

## Steps

1. Map every rule above to a test. Add what is missing: sign-in with both addresses during an email change, a link with an unknown country or location, a session of one tenant refused by another, a lookup when `defaultTenant` alone is down.
2. Run the dev stack with `make dev-seed` and click each path as `review.md` "Reachability" says.

## Tests

- The table of rules and tests, in Notes.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- `make test` passes.

## Carried over
