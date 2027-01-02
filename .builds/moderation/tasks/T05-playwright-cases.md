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

From T03: a report that ends in a problem, or that no tenant took, does not
count toward the 20 (`hubreports` deletes its `hub_sent_reports` row). A second
open report and each new idempotency key do count. A replay of one key answers
the stored outcome, also when the target is gone.
