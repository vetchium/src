# T26 Hub portal: Sign up by country

## Requirements

CS-SGN-001, CS-GEN-003, CS-GEN-004.

## Guides

`country-shards.md`, `ui.md`, `ux.md`, `typescript.md`, `hub-signup.md`, `writing.md`

## Exemplars

`hub-ui/src/pages/SignupPage.tsx`; T25's commit.

## Steps

1. Signup page by CS-SGN-001: one country field, the storage sentence, the location choice only with several tenants, and the notice about profile edits.
2. The signed-out "remembered region" store goes. The session keeps its tenant. Remove unused region components and locale keys in en, de, and ta.

## Tests

- `playwright/ui/hub-signup-form.spec.ts` and `hub-region-signup.spec.ts`: a country with one and with two tenants, a country whose tenant takes no signups, the storage sentence, a changed country on a second request.

## Checks

BRIEF "Common rules".

## Acceptance

- Screenshots of each changed Hub screen in three locales and on a phone width, checked by `ux.md`.

## Carried over
