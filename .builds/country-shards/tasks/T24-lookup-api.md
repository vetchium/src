# T24 API: Find the tenant of an account before sign-in

## Requirements

CS-LOG-003, CS-LOG-004, CS-LOG-005, CS-LOG-006.

## Guides

`country-shards.md`, `backend.md`, `typespec.md`, `hub-signup.md`, `orgs.md`, `federation.md`

## Exemplars

`facts/signup-signin.md` sections 6 and 7; the contract of `request-password-reset` as an operation without a session.

## Steps

1. Add `find-hub-account` and `find-org` (BRIEF Surface) to TypeSpec with companions, handlers, routes, and problems.
2. Hub: digest, directory read, and made-up tenant are always computed, then one is selected. The made-up tenant uses a new purpose of `identitydigest` over the ordered `tenants` of the country table. Log no address, digest, or answer.
3. A number missing from the copy refreshes it once. A directory failure is `503` for every address.
4. Rate limit in Traefik in every environment: one router for each of the two exact paths, with a higher priority and the middlewares `[cors-hub, account-lookup-limit]` (or `cors-orgs`), CORS first, so a browser can read the 429. Production: no trusted hop, no `depth`; the source is the connection. Dev, CI, and staging: `forwardedHeaders.trustedIPs` holds only the subnet of the edge or tunnel network, with `sourceCriterion.ipStrategy.depth: 1`; the edge trusts nobody. Set `ipStrategy.ipv6Subnet: 64`; if the pinned version refuses it, record the gap in `docs/todo.md`. Average 30 requests a minute, burst 20; CI gets a limit that the suite does not reach. The limit is for each tenant. Record values and trust in `backend.md`.
5. Remove the rate-limit item from `docs/todo.md` only for what this covers.

## Tests

- Playwright API: known, unknown, pending address; the same unknown address gives the same tenant from every tenant; same status, headers, and body shape; directory down (`ind1`); released domain; `429` over the limit with a client address of its own; a forged forwarding header does not avoid the limit; CORS.
- 429 has `Access-Control-Allow-Origin`; a preflight does not count; two client addresses have separate limits.

## Checks

BRIEF "Common rules".

## Acceptance

- No log line of a lookup holds an address.

## Carried over

From T23: `find-org` uses `directoryclient.ResolveOrgSignInDomain` (relay
`resolve-org-sign-in-domain`), never `ResolveOrgDomain`; `orgs.Directory` does
not list it yet.
