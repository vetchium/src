# T27 Orgs portal: Sign up by country and sign in by domain

## Requirements

CS-SGN-001, CS-LOG-001, CS-LOG-002, CS-LOG-004, CS-LOG-006.

## Guides

`country-shards.md`, `ui.md`, `ux.md`, `typescript.md`, `orgs.md`, `writing.md`

## Exemplars

The components of T25 and T26 in `portal-ui`; `facts/signup-signin.md` sections 3 and 4.

## Steps

1. Signup: the first step asks for the primary country (and the location), and the completion page no longer does.
2. Sign-in and forgot password: domain and email, the lookup by domain, "no organization uses this domain" for `org-domain-unknown`, and the country fallback. `?domain=` still fills the field.
3. A user of a suspended Org with a released domain signs in and reaches the restore page.
4. Remove the region picker from everything but Hub user search. Update `orgs.md`, `ui.md`, `backend.md`, `glossary.md`, and `hub-signup.md` for M4.

## Tests

- Playwright UI: Org signup in both countries of a tenant; sign-in to each tenant by domain only; unknown domain; suspended Org after release restores the domain; fallback while the directory is down.

## Checks

BRIEF "Common rules".

## Acceptance

- No signup, sign-in, or forgot-password screen asks for a tenant.

## Carried over

From T18: the signup request form of orgs-ui already has a required data country Select (`SignupRequestForm.tsx`, filtered by the region's countries); the completion form asks no country.

From T24: `find-org` answers `404` `vetchium-problem-details/org-domain-unknown`, else `{tenant_id}` (see T25, "From T24").

From T25: `@vetchium/portal-ui/account-lookup` (`homeTenant`, `AccountDirectoryUnavailableError`) and `@vetchium/portal-ui/home-country-fields` (`HomeCountryFields`, translations passed in) are shared; `hub-ui/src/features/regions/useHubHomeTenant.tsx` is the Hub wiring to copy. The lookup takes an `AbortSignal` (`apiRequest` now passes `signal`). Handle the ingress `429` by status, as hub `APIErrorAlert` does. Move the Orgs tests in `orgs-region-login.spec.ts` that expect a region field.
