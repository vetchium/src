# T19 Hub portal: Sign up by country and sign in without a region

## Requirements

CS-SGN-001, CS-LOG-001, CS-LOG-002, CS-LOG-006, CS-GEN-004.

## Guides

`country-shards.md`, `ui.md`, `ux.md`, `typescript.md`, `hub-signup.md`, `writing.md`

## Exemplars

`facts/signup-signin.md` sections 2, 4, and 8.

## Steps

1. Signup page by CS-SGN-001: one country field, the storage sentence, the location choice only with several tenants, and the notice about profile edits.
2. `portal-ui`: `findAccountTenant`, which tries tenants in the order of CS-LOG-002, checks the answer against the table, and reports "directory down" only when all fail. A deterministic refusal such as `429` is shown, not retried elsewhere.
3. Sign-in and forgot password: no region field. On "directory down" show the data country field, and the location when needed, and keep what the user typed.
4. The signed-out "remembered region" store goes. The session keeps its tenant. Remove unused region components and locale keys in en, de, and ta.
5. Update helpers in `playwright/lib` first (`region-ui.ts`, `portals.ts`), then the specs.

## Tests

- Unit tests of the lookup order, unknown tenant in an answer, and all-down.
- Playwright UI: signup with one and with two tenants; sign-in from a fresh browser to each tenant; two users of different tenants one after the other in one browser; forgot password; a mistyped address shows the normal error; the fallback while every lookup fails.

## Checks

BRIEF "Common rules".

## Acceptance

- Screenshots of each changed screen in three locales and on a phone width, checked by `ux.md`.

## Carried over
