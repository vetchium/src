# T25 Hub portal: Sign in without a region

## Requirements

CS-LOG-001, CS-LOG-002, CS-LOG-006.

## Guides

`country-shards.md`, `ui.md`, `ux.md`, `typescript.md`, `hub-signup.md`, `writing.md`

## Exemplars

`facts/signup-signin.md` sections 2, 4, and 8.

## Steps

1. `portal-ui`: `findAccountTenant`, which tries tenants in the order of CS-LOG-002, checks the answer against the table, and reports "directory down" only when all fail. A deterministic refusal such as `429` is shown, not retried elsewhere. It decides by status 429, because Traefik's body is not problem JSON.
2. Sign-in and forgot password: no region field. On "directory down" show the data country field, and the location when needed, and keep what the user typed.
3. Update helpers in `playwright/lib` first (`region-ui.ts`, `portals.ts`), then the specs that sign in.

## Tests

- Unit tests of the lookup order, unknown tenant in an answer, 429, and all-down.
- Playwright UI (`playwright/ui/hub-region-login.spec.ts`, renamed): sign-in from a fresh browser to each tenant; two users of different tenants one after the other in one browser; forgot password; a mistyped address shows the normal error; the fallback while every lookup fails.

## Checks

BRIEF "Common rules".

## Acceptance

- Screenshots of each changed screen in three locales and on a phone width, checked by `ux.md`.

## Carried over
From T04: portal tables now hold `tenants` and `countries` (`countryTenants` in `portal-ui/src/regions.ts`); TS names `RegionTable`/`PortalRegion` were kept. `location.*` strings exist in hub-ui and orgs-ui locales, `email.LocationName` in the backend; nothing renders them yet.

From T24: `POST /api/hub/find-hub-account` `{email_address}` and `POST /api/orgs/find-org` `{domain}` answer `{tenant_id}` (`typespec/{hub,orgs}/auth/account_lookup.ts`). `503` `account-lookup-unavailable` means that tenant cannot reach the directory (ind1 always, in CI); `429` has no body. The dev and staging limit is 30 a minute, burst 20, for each address, so the portal looks up once on each submit, never on typing.
