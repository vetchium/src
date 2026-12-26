# T34 Playwright: Cover messages between numbers, tenants, and moved numbers

## Requirements

CS-MSG-001 to CS-MSG-006, CS-CPY-001 to CS-CPY-003.

## Guides

`country-shards.md`, `playwright.md`, `federation.md`

## Exemplars

`playwright/api/mesh.spec.ts`, `global-directory.spec.ts`, `playwright/lib/{mesh,coordinator,ci-stack}.ts`.

## Steps

1. Follow, reply, quote, repeat, apply, and chat between two countries of one tenant, and between two tenants.
2. With the coordinator stopped: work inside one tenant, stored messages between known accounts, and each row of the design's table "When the directory is down".
3. Restart a tenant with the coordinator stopped.
4. Tests that stop a container go in `playwright/degraded/` with their own config and `workers: 1`. `make playwright-test-run` runs it after the API and UI suites. A helper in `ci-stack.ts` stops and starts a container, and `afterAll` always starts it and waits for `/healthz`.

## Tests

- The table of design section 7 mapped to tests, in Notes.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- `make test` passes.

## Carried over
