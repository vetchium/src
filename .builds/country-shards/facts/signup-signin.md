All paths are relative to /Users/psankar/vetchium/src. Line numbers come from the current tree.

## 1. signup-regions.json

**Copies**
| Env | File | Notes |
|---|---|---|
| dev | `config/signup-regions.json` | deu, ind1, sgp, usa1; default sgp; mounted by `docker-compose.json:5` |
| CI | `config/ci/signup-regions.json` | deu has `signupEnabled:false`; `docker-compose-ci.json:5` |
| staging | `deploy/staging/signup-regions.json` | `deploy/staging/region.json:468` (mounts :159, :203) |
| production | `deploy/production/signup-regions.json` | `deploy/production/{deu,ind1,sgp,usa1}/stack.json:681`; hash set in `deploy/production/Makefile:207` |
| profiling | `deploy/profiling/signup-regions.json` | only deu and sgp; `region.json:540`, `Makefile:233`; not checked by the drift test |

- **Schema:** `{defaultTenant, recommendations:{CC:tenant}, regions:[{tenantId, hostingCountry, signupEnabled, allowedCountries[], orgSignupEnabled}]}`.
- **Config key:** `signupRegionsFile` in every tenant config (`config/*.json:190`, `deploy/*/*/config.json`, `config/ci/fixtures/orgs-unavailable.json`). Loaded via `backend/internal/appconfig/config.go:31,262,560,1002`.
- **Go loader:** `backend/internal/regions/catalog.go` has `Load` :37 (unknown fields rejected), `Validate` :59, `Allows` :88, `SignupEnabled` :103, `OrgSignupEnabled` :115, `Region` :126, `TenantIDs` :141.
- **TS copies:** `portal-ui/src/regions/{dev,ci,staging,production}.json` add `apiOrigin`. Parser is `parseRegionTable` in `portal-ui/src/regions.ts:40` (strict members, `:30-38`).
- **Per-portal extras:** `hub-ui/src/app/regions/<env>.json` (mediaOrigin, hubPlans) and `orgs-ui/src/app/regions/<env>.json` (dnsOverHTTPS, allowSpecialUseDomains, orgPlans, mediaOrigin).
- **Drift test:** `backend/internal/appconfig/portal_regions_test.go:54` ties catalog, portal tables, tenant configs and Traefik host and CORS together.

**Consumers**
- hub-api: `backend/cmd/hub-api/main.go:60-70` (startup mismatch check), :185. `handlers/hub/auth/signup.go:82,110,237,256`, `handlers/hub/follows/search.go:36`, `handlers/hub/openings/search.go:71,109`.
- orgs-api: `backend/cmd/orgs-api/main.go:54-65`, :151, :172, :180 (`TenantIDs` for fan-out).
- A test also reads the CI file: `handlers/hub/openings/search_test.go:110`.
- Portal build: `portal-ui/src/portal-build.ts:25-36` returns apiOrigins, which `hub-ui/vite.config.ts:25` and `orgs-ui/vite.config.ts:28` put into CSP connect-src.
- Portal runtime: `hub-ui/src/app/regions.ts:35`, `orgs-ui/src/app/regions.ts:36`.
- Traefik does not read the catalog. CORS is static per tenant (`traefik/<t>.json` `cors-hub`/`cors-orgs`, `deploy/{staging,production}/<t>/traefik.json`), so any tenant already accepts the portal origin.

**Tenant API base URL:** `apiRequest(path,{tenantId})` uses `findRegion(table,tenantId).apiOrigin` (`hub-ui/src/api/client.ts:~44-65`, same in `orgs-ui/src/api/client.ts:~50-70`). Session requests use `createSessionAPIOrigin` (`portal-ui/src/region-selection.ts:103`). Dev origin is `http://<t>.api.vetchium.localhost`, staging is `<t>-api.vetchium.com`, production is `<t>.api.vetchium.com`.

## 2. Hub signup

- **UI:** `hub-ui/src/pages/SignupPage.tsx` (country :210-243, region derived :66-69, `RegionChoice`); `features/signup/{RegionChoice.tsx, CheckEmail.tsx, regions.ts}` (`eligibleRegions` :9, `recommendedRegion` :22); `features/regions/names.ts`; `pages/CompleteSignupPage.tsx` (`HomedElsewhere` :37-60, link region :74, details query :89, auto sign-in :100-143). API wrappers `hub-ui/src/api/hub.ts:201-228`.
- **Contract:** `typespec/hub/auth/signup.tsp`. RequestSignup {email_address, display_name, preferred_language, resident_country} + Idempotency-Key; GetSignupDetails {signup_token}; CompleteSignup {signup_token, password}. Already lists `RateLimitExceeded`. No tenant field.
- **Routes:** `backend/internal/routes/hub_routes.go:34-38`.
- **Handler:** `backend/handlers/hub/auth/signup.go`: directory resolve :66-78, elsewhere email :80-102, admission `s.Regions.Allows(s.TenantID, ResidentCountry)` :110, `CreateHubSignupRequest` :138, CompleteSignup :220-282.
- **Queries:** `backend/internal/db/queries/hub_signup.sql`: `CreateHubSignupRequest` :1, `GetHubSignupDetails` :225, `PrepareHubSignupCompletion` :302, `FailHubSignupCompletionRegisteredElsewhere` :790, `CompleteHubSignup` :917.
- **Tables:** `db/migrations/00001_init.sql`: `hub_signup_requests` :1096, `hub_signup_completions` :1137 (`conflicting_home_tenant_id` :1159).
- **Repeat request:** `ON CONFLICT (email_address) WHERE active DO UPDATE` replaces id, name, language, country and token in place, only `WHERE consumed_at IS NULL`. The design instead needs end-old plus insert-new when the country changes. An existing local account gets the same 202 and is audited.
- **Registered elsewhere:** at request time, the `signup-registered-elsewhere` outbox kind (templates in `backend/internal/email/templates/<locale>/`; `workers/deliver_hub_email.go:59-61,164,230` uses the raw tenant id as `RegionLabel`). At completion, `backend/internal/hub/signupcompletion/service.go` `failRegisteredElsewhere` :435-480, then 409 `hub-account-homed-elsewhere` {tenant_id, hosting_country}.
- **Email link:** `handlerauth.EmailLink(base, path, tenantID, token)` in `backend/internal/handlerauth/email_link.go:8` yields `?region=<t>&token=`. Read by `regionFromSearchParams` (`region-selection.ts:88`).
- **EmailLink call sites:** hub `signup.go:86,124`, hub `password.go:56`; orgs `signup.go:126`, orgs `password.go:53`, `orgs/users/invitations.go:51`; `workers/queue_hub_application_emails.go:87`, `queue_hub_message_emails.go:72`.
- **Regex dependents:** `backend/cmd/dev-seed/{orgs.go:30,33, hub_profiles.go:44,216}` and `playwright/lib/portals.ts:~45`.

## 3. Org signup

- **UI:** `orgs-ui/src/pages/SignupPage.tsx` (region Select :52-75; no country); `features/signup/SignupRequestForm.tsx` (:42-192; domain plus local part; `allowSpecialUseDomains` :53-61; disabled without tenant :125); `pages/CompleteSignupPage.tsx` (region :91, `org_country` :152 and :300-313, redirect `loginPath(domain)` :118). API `orgs-ui/src/api/orgs.ts:501-515`.
- **Contract:** `typespec/orgs/auth/signup.tsp`. Request {email_address, preferred_language}. Complete {signup_token, org_display_name, **org_country** :54, accepted_terms_version, password}. Routes `orgs_routes.go:39-45`.
- **Handler:** `backend/handlers/orgs/auth/signup.go`: special-use check :44, `resolveDomainOwner` (ResolveOrgDomain) :170-197, `createSignupRequest` :95, completion :229-278.
- **Completion service:** `backend/internal/orgs/signupcompletion/service.go`: country at :85, :173, :502.
- **Queries:** `org_signup.sql`: Create :1, GetDetails :91, CheckOrgDomainAdmission :112, Prepare :179, CreateProvisioningOrg :412.
- **Tables:** `org_signup_requests` :2096 (no country column), `org_signup_completions` :2132, `orgs.country` :1658, `org_signup_blocked_domains` :2055. Supersede index is `org_signup_requests_active_email_idx` :2118.
- **Emails:** `org-signup-dns-instructions` and `org-signup-link`.

## 4. Sign-in and password

| Screen | Hub (`hub-ui/src/pages/`) | Orgs (`orgs-ui/src/pages/`) |
|---|---|---|
| Sign-in | `LoginPage.tsx`: `useExplicitRegionSelection` :29, `hubAPI.login` :27, `RegionField` :73, submit disabled :110 | `LoginPage.tsx`: :48, :46, :123, :180; fields domain :133, email, password; `?domain=` prefill :38 |
| TOTP | `TwoFactorPage.tsx` (redirect :59) | `TwoFactorPage.tsx` |
| Forgot | `ForgotPasswordPage.tsx`: `useSelectedRegion()` :17 (preselected) | `ForgotPasswordPage.tsx`: :26, domain :71 |
| Reset | `ResetPasswordPage.tsx`: link region :23 | `ResetPasswordPage.tsx`: :26 |

- **Region widgets:** `{hub,orgs}-ui/src/features/regions/RegionField.tsx`. `AcceptInvitationPage.tsx:39` also uses the link region.
- **Shared components:** `portal-ui/src/region-picker.tsx` (`useRegionSelection` :13, `useExplicitRegionSelection` :26, `RegionPicker` :46). `region-selection.ts` (`findRegion` :4, `initialRegion` :18, `createRegionStore` :47, `createRegionalSessionStorage` :134).
- **Remembered keys:** localStorage `vetchium.hub.region` and `vetchium.orgs.region`.
- **Operations:**
  - `login` {email_address, password, remember_me?} (Org: {domain, email_address, password})
  - `login/tfa` {login_challenge_token, totp_code}
  - `login/recovery-code`
  - `request-password-reset` {email_address} (Org adds domain)
  - `complete-password-reset` {reset_token, new_password}
- **Contracts and routes:** `typespec/{hub,orgs}/auth/{login,password,totp}.tsp`; `hub_routes.go:39-56`, `orgs_routes.go:46-63`.
- **Handlers:** `handlers/{hub,orgs}/auth/{login,password,totp}.go`. None calls the directory or the digest at sign-in or reset.
- **Queries:** `GetHubUserForLogin` (`hub_auth.sql:1`, by email), `GetOrgUserForLogin` (`org_auth.sql:3-23`, by domain plus email; allows suspended; prefers non-released domains), `hub_password.sql` / `org_password.sql` `Create*PasswordReset` :1.

## 5. Org domain release

- **Lifecycle:** `backend/internal/orgs/domainverification/service.go`: `ReleaseExpired` :177, `DriveDirectoryCommands` :216, `apply` :286 (reclaim on present result :306-341), `release` :384, `reclaim` :410.
- **Queries:** `org_domains.sql`: `BeginOrgDomainRelease` :228 (releasing and suspend, plus `org-suspended` mail), `CompleteOrgDomainRelease` :312, `BeginOrgDomainReclaim` :348, `CompleteOrgDomainReclaim` :378, `RejectOrgDomainReclaim` :436. The local `org_domains` row survives as `released` (`00001_init.sql:1700`).
- **Directory deletion:** `backend/internal/globaldirectory/org.go` `ReleaseOrgDomain` :186-216 calls `DeleteOrgDomain` (`globaldb/queries/org_directory.sql:73`). `ClaimOrgDomain` :219-260 re-inserts it.
- **Other directory facts:** `ResolveOrgDomain` (:59; SQL :1-11) sees only active principals. The reaper (SQL :99) deletes reservations. Table is `db/global-migrations/00001_init.sql:222` (domain PK, one domain per Org index :236). A "released" marker needs schema work because the PK blocks another Org's claim.
- **Suspended Org after sign-in:** `orgs-ui/src/components/common/ProtectedRoute.tsx:~20-29` redirects to `paths.restoreDomain` (`RestoreDomainPage`, `features/domain/DomainCheck.tsx:90`). The backend `middleware.RequireActiveOrg` (`middleware/orgs_auth.go:109`) leaves reauthenticate, password, TOTP, my-info, check-domain, list-permissions and the billing routes open.

## 6. Rate limiting and client IP

- **No rate limiting exists.** No Traefik ratelimit and no middleware (`docs/todo.md:183`). The `rate-limit-exceeded` problem exists but is only used for DB-counted email change and professional email codes.
- `agent-guides/backend.md:58` requires rate limits, size limits and proxy trust to be in Traefik.
- **No Go code reads client IP** (no RemoteAddr or X-Forwarded-For use), and no Traefik `forwardedHeaders.trustedIPs` is set.
- **Hop chains differ:**
  - Dev/CI: edge Traefik (`traefik/edge.json`) then per-tenant Traefik (`traefik/<t>.json`, host `<t>.api.…`), so the regional Traefik sees the edge's IP unless trust or an ipStrategy is set. Args at `docker-compose.json` `traefik-deu` (`docker-compose-ci.json` likewise).
  - Staging: cloudflared (`deploy/staging/cloudflared.yml`) then `traefik-<t>:80`, so the source is the tunnel.
  - Production: direct on :443 (`deploy/production/<t>/stack.json:71-100`).
- **Registering an unauthenticated operation:** add to `typespec/{hub,orgs}/auth/*.tsp` under `@route("/api/hub|orgs")` (roots imported via `typespec/hub/hub.tsp` and `orgs/orgs.tsp`, from `typespec/main.tsp`), with hand-kept `.ts` and `.go` mirrors. Problems go in `typespec/problem/{hub,orgs}/`. Register with plain `mux.HandleFunc` (no auth wrapper) in `hub_routes.go:34-56` or `orgs_routes.go:39-63`. Traefik's `PathPrefix(/api/hub/)` already routes it. `playwright/api/regional-api-cors.spec.ts` covers CORS.

## 7. Directory access and digest key

- **Path:** hub-api and orgs-api call their own mesh-api `/mesh/directory/*` (`routes/mesh_routes.go:14-66`) with `directoryclient.MeshPrefix`; mesh-api calls the coordinator over mTLS (`cmd/mesh-api/main.go:78`). Operations are in `typespec/directory/directory.tsp:398-557`.
- **Client methods** (`backend/internal/directoryclient/client.go`): `ResolveProfileSlug` :87, `ResolveOrgDomain` :138, `ResolvePrincipal` :161, `ResolveHubAccountEmail` :218, plus reserve/activate/release/claim commands.
- **Unauthenticated use today:** only `ResolveHubAccountEmail` (hub request-signup) and `ResolveOrgDomain` (orgs request-signup and completion). Both already return `home_tenant_id`.
- **Lookup gaps:** the digest resolve ignores `pending_change` claims (`globaldb/queries/hub_email_directory.sql:1`; `globaldirectory/hub_email.go:139`). `ResolveOrgDomain` misses released domains.
- **orgs-api directory interface:** `backend/internal/orgs/server.go:31-42`.
- **Digest key holders:** hub-api (`cmd/hub-api/main.go:55-59`, via `hub.AccountEmailDigester`, `hub/server.go:37-79`), workers (`cmd/workers/main.go:68-72`) and the profiling-seed tool. orgs-api does not hold it. mesh-api and the coordinator are forbidden by `backend/internal/architecture/identity_digest_boundary_test.go`. Secret path is at `appconfig/config.go:28,1198`.

## 8. i18n and shared components

- **Locale files:** `hub-ui/src/i18n/locales/{en,de,ta}.ts` and `orgs-ui/src/i18n/locales/{en,de,ta}.ts`.
- **Hub `en.ts` blocks:** `region` :63, `login` :69, `twoFactor` :83, `signup` :92 (region keys :105-116), `completeSignup` :124-142, `forgotPassword` :146, `resetPassword` :154, `errors` :191 (:220, :223 wrong region).
- **Orgs `en.ts` blocks:** `errors` :121 (:129, :141), `signup` :188-194, `completeSignup` :266, `region` :314, `login` :319, `forgotPassword` :342, `resetPassword` :351.
- **Email locales:** `backend/internal/email/templates/{en-US,de-DE,ta}/`.
- **Country helpers:** `hub-ui/src/i18n/countries.ts`, `orgs-ui/src/features/account/countryOptions`.
- **Shared region code:** `portal-ui/src/{region-picker.tsx, region-selection.ts, regions.ts}` with tests `region-selection.test.ts` and `regions.test.ts`.

## 9. Playwright

- **Helpers** (`playwright/lib/`):
  - `region-ui.ts`: `chooseRegion` :77, `expectSelectedRegion`, `regionPicker`, `recordRegionalAPIHosts`, fixtures `hubUser(tenant)` / `org(tenant)`; `REGION_COUNTRIES`.
  - `portals.ts`: `apiOrigin`, `rememberRegion`, `emailedLinkToken`.
  - `hub-signup.ts`: `signup` / `login` by API.
  - `orgs-api.ts`: `OrgsAPI(request, tenant="sgp")`, `signupOrg` :1555, `cleanupOrg` :1617.
  - `orgs-ui.ts:18`: `signIn(..., region="sgp")`.
  - `hub-api.ts:72`: `HubAPI` defaults to sgp.
- **Tenant choice:** explicit `TestTenant` `"deu"|"sgp"|"ind1"|"usa1"` (`admin-db.ts:51`). Default is sgp. ind1 cannot reach the coordinator in CI (fail-closed cases). CI deu has Hub signup disabled. Default resident country in `signup()` is FR.
- **Core UI specs** (`playwright/ui/`): `hub-region-{signup,login,links,token-binding}`, `orgs-region-{login,links}`, `hub-signup-{form,completion,refusal}`, `orgs-signup`, `orgs-auth`, `hub-profile-signin`, `hub-foundation`, `orgs-foundation`, `hub-account-security`.
- **Core API specs** (`playwright/api/`): `hub-auth`, `hub-signup-admission`, `hub-global-email`, `orgs-signup`, `orgs-auth`, `orgs-domain`, `orgs-unavailable`, `global-directory`, `mesh`, `regional-api-cors`, `portal-headers`.
- **Wider impact:** about 45 more UI specs sign in through these helpers or pages, so changing the sign-in flow should be done in the helpers first.
- **Run:** `make playwright-test` (Makefile:667); `make test-go` (:466).
