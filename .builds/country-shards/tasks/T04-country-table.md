# T04 Regions: Replace signup regions with a country table

## Requirements

CS-TAB-001, CS-TAB-002, CS-GEN-002.

## Guides

`country-shards.md`, `backend.md`, `ui.md`, `typescript.md`, `hub-signup.md`, `orgs.md`

## Exemplars

`facts/signup-signin.md` section 1; `backend/internal/regions/catalog.go`; `portal-ui/src/regions.ts`; `backend/internal/appconfig/portal_regions_test.go`.

## Steps

1. Replace every `signup-regions.json` with `country-table.json` in the format of CS-TAB-001, and config key `signupRegionsFile` with `countryTableFile`. Derive `countries` from today's `recommendations`; every other country that signup accepts goes to `defaultTenant`. Locations: `germany`, `india`, `singapore`, `us-east`.
2. In CI only: `CA` is in `usa1` and `sgp`, and `NP` is in `ind1`, also in the CI portal tables. Keep `hubSignupEnabled: false` for `deu` in CI.
3. Rename `backend/internal/regions` to `backend/internal/countrytable`: load, strict validation (each country once, known tenants, unique locations, `defaultTenant` present, every accepted country present), and lookups by country, tenant, and (country, location).
4. Change the portal tables and `parseRegionTable` in the same way, with display names of the locations in all three locales of `hub-ui`, `orgs-ui`, and the email templates.
5. Keep today's screens working: derive the existing region choice from the new table. T25 and T27 replace the screens.
6. Extend the drift test over all environments, profiling included.
7. Admission changes here. A tenant accepts only a country that the table gives it, for Hub at `request-signup` and for Org at `complete-signup`. Until T18 the refusals are the existing problems. In the same commit, `playwright/lib/hub-signup.ts` gets `DEFAULT_COUNTRY: Record<TestTenant, string>` = `{deu: "DE", ind1: "IN", sgp: "SG", usa1: "US"}` in place of the default `FR`. Change `dev-seed` and every spec that pairs a tenant with a country that it does not hold.

## Tests

- Loader tests for each validation rule in Go and TypeScript.
- Drift test.
- Existing region Playwright specs pass.

## Checks

BRIEF "Common rules".

## Acceptance

- `git grep -i signup-regions` finds nothing outside `docs/`.

## Carried over
