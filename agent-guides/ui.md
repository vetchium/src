# UI

Applies to `admin-ui/`, `hub-ui/`, `orgs-ui/`, and `portal-ui/`. Screen
design (layout, saving, states, copy) is in [`ux.md`](ux.md).

## Stack

- React 19, Vite, strict TypeScript, Ant Design 6 (the only component library
  without explicit approval), TanStack Query for server state, React Router,
  react-i18next, react-markdown 10.1.0 (approved for Opening descriptions),
  Ajv when an API supplies a JSON Schema.
- Import wire types from `typespec/<path>`.
- Every user-visible string goes through react-i18next, including titles,
  placeholders, validation, empty and loading states, alt text, and
  accessibility labels; brand names and numbers too. No literal text in TSX.
  Built-in component text comes from Ant Design locales.
- Never store a `t()` result: it keeps its language. A `Form` rule's message, a
  validator's rejection, and an error kept in state take `localized` from
  `@vetchium/portal-ui/localized`; `form.setFields` takes `fieldErrors` of it.

## Ant Design

- The installed version is the API: read its declarations in
  `node_modules/antd` before using or changing a component; never code from
  memory or older examples.
- Never use anything marked `@deprecated` there, even if it compiles (TypeScript
  and Biome do not flag deprecated props); migrate every use when upgrading.
- Prefer components, layout primitives, variants, and tokens over CSS. Keep the
  default look; an app-wide theme goes in `ConfigProvider` tokens.
- Never restyle cards, typography, spacing, colors, or responsiveness in
  one-off CSS, and never target `.ant-*` selectors. Custom CSS only for small
  app structure or branding.
- `PortalProviders` turns off Ant Design motion (`token.motion`) while the
  browser prefers reduced motion; never animate outside Ant Design motion:
  custom animation runs only while `theme.useToken().token.motion` is on.
- Never use `Affix`: it moves its content from a scroll handler a frame after
  each scroll, so a click right after scrolling lands beside its target. Keep
  content in view with `SidePanel` (CSS `position: sticky`).
- AI controls carry `ThambiIcon` and a running AI operation shows
  `ThambiSpinner` (`@vetchium/portal-ui/thambi`). Every other wait uses Ant
  Design `Spin` or `LoadingOutlined`; the bee always means AI.

## Shared package (`portal-ui`)

- Behavior used by more than one portal lives here: shell, auth concurrency,
  session storage, preferences, idempotency, problem handling, `returnTo`
  validation, region selection, security headers, account-security cards. A
  second portal needing a behavior moves it here in the same change.
- Stay portal-agnostic: no imports from a portal, no portal names, no
  branching on the caller, no hard-coded translation keys, storage keys,
  routes, or endpoints; take them as parameters or adapters.
- Shared mechanism does not make a capability shared: supported locales,
  defaults, and navigation stay owned by each portal.
- Every export reaches every portal; verify each consumer. Add new modules to
  the `exports` map in `package.json`. There is no build; portals compile the
  source.

## Portal structure

- `src/app/` providers and routes; `src/pages/` route components;
  `src/features/<feature>/` a domain capability's hooks, types, forms, and
  components; `src/components/common/` shared presentation; `src/i18n/` locale
  setup and resources. A route-only page gets no feature directory.
- HTTP calls live in `src/api/` or a feature's `api.ts`; components never call
  `fetch`.
- Each portal declares the locales it ships complete. Match browser languages
  against that list (`Intl`/CLDR); never send an unsupported tag to the API.
- Use Ant Design directly; a wrapper must add shared behavior, accessibility,
  or configuration used in several places.
- Explicit `Form` and `Table` (server-side pagination) over generic CRUD
  abstractions.
- Never follow `next_pagination_key` in a loop to show a list, a count, or one
  item: show one page with `Table` pagination or "Show more", and read counts
  and single items from their own operations ([`typespec.md`](typespec.md)).
  Exceptions: an export the user starts, and a list whose size the server
  caps, with the cap stated at the loop.
- Keep API data in wire shape; convert only where the UI needs it.

## Dates and times

- Format every wire timestamp with `useDateTimeFormat` from
  `@vetchium/portal-ui/date-time`; never `toLocaleString` or an ad hoc
  `Intl.DateTimeFormat`.
- A moment shows the browser's time zone and names it (`dateTime`, `time`,
  `preciseDateTime`). A date alone (`date`) omits the zone.
- The formatting locale is the browser's first preferred locale of the portal
  language (en-GB conventions in the English portal), else the portal language.
- Calendar months (`YYYY-MM`) are not moments: format them in `UTC`.

## Global portals and regions

- Hub (`vetchium.com`) and Orgs (`orgs.vetchium.com`) are one static build
  each for all regions. No regional Hub or Orgs hosts, no redirects from old
  ones. Staging serves the same builds from the `hub-ui-staging` and
  `orgs-ui-staging` images.
- Admin stays regional, same origin as its API, with `runtime-config.sh`.
  Never put it on the static host: a static-host account must not control code
  holding Admin tokens.
- The static host serves build output only: no proxy, edge function, or server
  rendering (a third party would see tokens and personal data). Search
  indexing, if ever, renders in the home region.
- Portals call `<region>.api` hosts cross-origin ([`backend.md`](backend.md)).
- Region tables are compiled in: `portal-ui/src/regions/<env>.json` (API
  origin, location, signup flags, countries, default) and
  `hub-ui/src/app/regions/<env>.json` (media origin, offered plans).
  `VITE_VETCHIUM_ENVIRONMENT` (`dev`, `ci`, `staging`, `production`) selects
  them; the build fails without it. Staging and production require HTTPS
  (`servesHTTPS`). `TestPortalRegionTablesMatchCheckedInConfiguration`
  ties them to tenant configs, `country-table.json`, and Traefik hosts and
  CORS. Each location has a display name in every portal and email locale.
  Adding a region means rebuilding both portals.
- Hub and Orgs read no runtime config; the fallback locale is build-time
  `en-US`.
- No personal data leaves the browser before submit. Hub sign-in and
  forgot-password then send the email address to a lookup (`homeTenant` from
  `@vetchium/portal-ui/account-lookup`, CS-LOG-002) and the request only to
  the tenant it names; they show `HomeCountryFields` only when no tenant can
  look accounts up. Orgs sign-in and forgot-password send only to the chosen
  region and show `RegionPicker` first; Hub signup takes the region from the
  chosen country and shows `DataLocation`
  ([`hub-signup.md`](hub-signup.md)), and Orgs signup lists eligible regions
  directly. Orgs sign-in starts empty, ignores remembered and link regions, and
  requires an explicit choice before submission. The sign-in that ends Hub
  signup uses the emailed link's region, without a lookup. Hub shows a region
  by its hosting country, adding the tenant id only when two regions share
  one. Orgs forgot-password preselects the remembered region, else the first
  region of the browser's country, else the table default.
- A failed sign-in names invalid credentials, on Orgs together with a possibly
  wrong region; never identify or suggest the account's home region.
- A session token belongs to the region that issued it; the stored and
  in-memory session carry that region, and session requests go only there
  (`createSessionAPIOrigin`, `createRegionalSessionStorage`).
- Signed-out flows (sign-in, TOTP, forgot and reset password, signup, emailed
  links) pass their region explicitly, which sends no token. A sign-in carries
  its region through the challenge to the session. The picker, a link, or
  another tab never decides where a token goes.
- Emailed links carry `country` and `location`
  ([`country-shards.md`](country-shards.md), CS-SGN-004); read them only with
  `regionFromEmailLink`. A missing or unknown pair shows the invalid-link state;
  never fall back to another region. The Applications page, which the session's
  region already serves, ignores such a pair, and sign-in ignores every pair.
- Security headers come from `@vetchium/portal-ui/portal-build` (static-host
  `_headers` and `_redirects`, nginx include for dev and CI). Never hand-write a
  CSP or noindex rule; change the policy in the portal's `vite.config.ts`. Vite
  configs import only `portal-build`, `portal-environment`, and
  `security-headers`, which have no dependencies.
- `/u/` and `/org/` responses send `X-Robots-Tag: noindex` and render
  `NoIndex`; never disallow them in `robots.txt` (crawlers must fetch to see
  noindex). Org and Opening pages require a signed-in Hub user.
- Expand, then contract ([`backend.md`](backend.md)): a published portal must
  work against every region during a rolling upgrade.
