# T05 Playwright: Cover reports and moderation cases

## Requirements

MOD-REP-001 to MOD-REP-009, MOD-CAS-001 to MOD-CAS-007, MOD-PRM-001.

## Guides

`playwright.md`, `moderation.md`.

## Exemplars

- `playwright/api/hub-post-replies.spec.ts`, `admin-hub-signup-domains.spec.ts`.
- `playwright/lib/hub-posts.ts`, `admin-api.ts`, `admin-fixtures.ts`.

## Steps

1. `playwright/lib/moderation.ts`: typed calls for every operation and a helper
   that makes an administrator with given permissions.
2. `playwright/api/hub-reports.spec.ts`: each target type in the reporter's
   region and in another region, and each problem.
3. `playwright/api/admin-moderation-cases.spec.ts`: list, filters, pages, count,
   get, open by each reference form, each permission, a signed Article image
   that loads, and the audit events without words.

## Checks

`make playwright-check`, `make test-environment`, then the two spec files.
Milestone checks: `make sql-check`, `make -k -j4 test-static-ready`.

## Acceptance

- Each problem of the report, list, count, get, and open operations has a test,
  or a reason in `PLAYWRIGHT_UNTESTABLE_VARIANTS`.

## Carried over
