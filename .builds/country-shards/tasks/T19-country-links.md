# T19 Signup: Name the country and location in links and emails

## Requirements

CS-SGN-004, CS-GEN-004.

## Guides

`country-shards.md`, `hub-signup.md`, `orgs.md`, `backend.md`, `playwright.md`, `writing.md`

## Exemplars

`facts/signup-signin.md` section 2 lists the eight `EmailLink` call sites and the regular expressions that read links.

## Steps

1. `EmailLink(base, path, country, location, token)` at all call sites, both portals' link parsers, `dev-seed`, and the Playwright link helper. A link with an unknown pair shows the page's normal "link not valid" state.
2. `hub-account-homed-elsewhere` carries `data_country` and `location`.
3. Send the email also when the existing account is in this tenant; today `existing_account_audit` only writes an audit event. Rename the kind to `signup-already-registered`, with `data_country` and `location` of the account in the payload, in all locales. The `hub.signup.rejected` audit payload holds `country_shard_id` in place of `home_tenant_id`. Update GU-SIG-002, 003, and 004.

## Tests

- An existing account's email names its country and location in all locales, for an account in this tenant and in another. The API answer stays the same.
- `playwright/ui/hub-region-links.spec.ts` and `orgs-region-links.spec.ts` with the new links.

## Checks

BRIEF "Common rules".

## Acceptance

- No link or email names a tenant id.

## Carried over
