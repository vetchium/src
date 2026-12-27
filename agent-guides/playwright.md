# Playwright

Applies to `playwright/`: API tests in `api/`, browser tests in `ui/`.

## Writing tests

- Import wire types from `typespec`; read the `.tsp` and `.ts` before writing
  requests or assertions.
- API clients get a typed method for valid payloads; malformed input goes
  through a clearly named raw method taking `unknown`.
- Use the `request` and `page` fixtures of the `test` exported by
  `lib/admin-fixtures.ts`; only they record API coverage.
- Locate by role, label, or test id, not CSS structure or translated text.
- Retrying assertions or explicit waits only; never a fixed sleep.
- The config sets `contextOptions.reducedMotion: "reduce"`, which stops
  portal animations; never override it. Playwright hit-tests only the press, so a click on a
  moving element can miss while the action still passes.
- Assert observable API or UI behavior. Database helpers are for setup and
  cleanup only.

## Isolation

The suite is `fullyParallel` against one shared stack, with a capped worker
count. Any test may run at any moment, on any worker, repeatedly.

- Give every created email, domain, user, and resource a UUID-backed id
  (`uniqueTestID`, `uniqueTestEmail` in `lib/test-id.ts`, or a domain
  factory).
- Each test creates and deletes its own data through a fixture or
  `try`/`finally`, including partial setup after a failure.
- No shared mutable state: no module globals, `beforeAll`, ordered `describe`,
  `serial`, `workers: 1`, project dependencies, or global setup. Change the
  worker cap only with evidence from a clean full run.
- Seed data is read-only. CI loads `db-seed` but not `dev-seed`; never depend
  on `dev-seed` fixtures.
- Tenant-wide admin invariants run only in `ISOLATED_TENANT` (`deu`); never
  create administrators there.
- Scope mailbox, audit, and list queries to the test's own ids. An address can
  receive several messages: search for the expected one, never trust the
  newest.
- Fault-injection triggers on shared tables take `AUDIT_FAULT_LOCK`
  (`lib/admin-db.ts`) in the same transaction; parallel DDL deadlocks without
  it. An audit-failure trigger goes on `auditFaultTable()`, the current
  month's `audit_events` partition, never on the partitioned parent: DDL on
  the parent locks every partition and deadlocks with audit writes.
- Cleanup takes row locks in the order a running server transaction does, or
  in separate transactions. A deliverer applying an event locally locks the
  watermark, then the projection or agency pointer row, then `hub_users` (a
  notice's foreign key), and completes the outbox row last. So delete
  `hub_application_projections` and `hub_agency_pointers` before
  `hub_users`, never by cascade, and never delete `federation_outbox` rows in
  the transaction that deletes `federation_event_watermarks`.
- A test changing singleton configuration restores it and uses a tenant or
  namespace no other test shares; if none exists, raise it.

## Hosts and regions

- UI tests open `HUB_PORTAL` and `ORGS_PORTAL`; API tests call
  `apiOrigin(tenant)` (`lib/portals.ts`). Admin stays at
  `admin-ui.<region>.localhost`, the config `baseURL` (`PLAYWRIGHT_BASE_URL`
  overrides it).
- A test signing in through a portal fills the email address, or the Org domain,
  and chooses no region. `chooseRegion` (`lib/region-ui.ts`) sets the region
  select of Hub user search.
- Read emailed links with `emailedLinkToken` (checks `location=`) and open them
  as emailed; build one with `linkPlace`.

## Required coverage

- A new or changed API updates `api/` in the same change: every non-`5xx`
  response in the contract's union, asserting status, problem type, required
  headers, and body; `5xx` where it can be injected safely. A table-driven test
  counts only if it names the endpoint. Responses owned by planned ingress
  middleware stay in the contract with a note.
- Cover the success transition and negative invariants (an existing session
  kept, state unchanged after a rejection). Handler unit tests do not cover
  routing, middleware, encoding, or database predicates.
- A new or changed UI behavior updates `ui/`: success plus every validation,
  server error, cancel or back, route guard, session state, and security
  boundary. Test both sides of a time or permission boundary with a margin.
- Each new or changed screen, tab, dialog, and action that needs a path has a
  journey test. It starts where the path starts (home page after sign-in, or
  the sign-in page) and reaches the item only by clicks
  ([`ux.md`](ux.md), "Reachability"). Other tests may `goto` a URL.
- Before calling it done, map every contract response and UI behavior to a
  named test; a test count is not coverage.

## Coverage report

Commands are in [`verification.md`](verification.md).

- Fails on any response the contract does not declare: an unknown operation
  (any status, `404` included), an undeclared status or problem type, or a
  problem response without a type. Missing coverage is listed, not failed.
- A browser error response whose body is lost to navigation is not recorded.
- `429` and `500` are excluded. Exempt a declared variant only via
  `PLAYWRIGHT_UNTESTABLE_VARIANTS` in `scripts/api-coverage-report.ts`.

## CI stack

- `docker-compose-ci.json` is a standalone copy of the local topology, never
  an overlay, include, or generated file. Sync services, networks, secrets, and
  health checks by hand.
- CI configs live in `config/ci/` (`ci` environment, short timings).
- UI tests drive Chromium in the CI-only `playwright-browser` container
  (`playwright/browser-server/`); `connectOptions.exposeNetwork` carries its
  loopback requests back to this host. On a macOS host, Chromium fails every
  pending request, loopback included, with `net::ERR_NETWORK_CHANGED` whenever
  the host renews an address. Keep the image tag and `playwright-core` on the
  `@playwright/test` version.
- Read a download with `createReadStream()`; a remote browser has no `path()`.
- A test that stops a container or changes what every other test depends on
  goes in `playwright/degraded/` (own config, `workers: 1`, run by
  `make playwright-test-run` after the other suites). It stops a service with
  `stopService` and always starts it again with `startService`, also after a
  failure, and restores any directory change.
- Run SQL through `sqlScalarForTenant` and `globalSQLScalar`, which reuse one
  psql session per worker; reach other containers with `docker exec` on
  `ciContainer(service)`. Never `docker compose exec` per call: loading the
  project costs about 0.2 s of CPU each time.
- CI-only `orgs-api-unavailable` listens on `127.0.0.1:18084`, shares the sgp
  test database, and uses `config/ci/fixtures/orgs-unavailable.json` with Org
  signup disabled. Mount its own country table
  (`config/ci/fixtures/orgs-unavailable-country-table.json`);
  attach `orgs_fixture_access` so Docker can publish the loopback port. Use it
  for unavailable-service responses; never toggle a shared running tenant's
  configuration in tests. Its country table also names `gone`, a tenant that
  never answers, so a search or read that fans out to every tenant can show an
  unavailable one.
- CI `ind1` has no path to the coordinator; its stored `country_shards` come
  from the one-shot `country-shards-copy-ind1` service.
- Tenants keep a looked-up account's number for ever. Change where an account
  is only with `moveGlobalPrincipal`, which also clears those copies.
