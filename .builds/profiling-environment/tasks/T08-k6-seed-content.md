# T08 Load: Add the k6 client and the seed-content scenario

## Requirements

PRF-LOAD-001 to PRF-LOAD-005

## Guides

`agent-guides/profiling.md`, `typescript.md`, `typespec.md`, `posts.md`,
`openings.md`, `hiring-pipeline.md`, `federation.md`, `verification.md`,
`writing.md`.

## Exemplars

- Content flows: `backend/cmd/dev-seed/org_openings.go`,
  `backend/cmd/dev-seed/applications.go`, `backend/cmd/dev-seed/hub_posts.go`
  (operation paths, request bodies, which region's API a cross-region call
  goes to).
- Wire types: `typespec/hub/**/*.ts`, `typespec/orgs/**/*.ts`.
- Check targets: root `Makefile` `playwright-check-ready` and
  `playwright-check`, `test-dependencies`, `test-static-ready`;
  `dev/test-runner/Dockerfile`.

## Steps

1. Add `deploy/profiling/k6/package.json` (private; devDependencies
   `typescript` and `@types/k6` pinned, `package-lock.json` committed) and
   `tsconfig.json` (`noEmit`, `strict`, include `scenarios/` and `lib/`, and
   the TypeSpec companions it imports).
2. Add `lib/accounts.ts`: load `/state/accounts.json` once into a
   `SharedArray` per region and role; pick users by `__VU` and `__ITER`.
3. Add `lib/client.ts`: `hub(region, token)` and `orgs(region, token)` helpers
   that POST JSON with the bearer token to the region's base URL and set the
   tags of PRF-LOAD-004. Use only `import type` from the companions, so k6
   runs the file unchanged.
4. Add `scenarios/seed-content.ts` per PRF-LOAD-005: a `per-vu-iterations` or
   `shared-iterations` setup that, per region, makes each Org create and
   publish `OPENINGS_PER_ORG` Openings, then each Hub user follow, post,
   reply, and apply, with 30% of follows and applications crossing regions,
   then each Org user moves candidacies through stages, schedules interviews,
   and makes offers. Fail the iteration on an unexpected status with a check
   naming the operation.
5. Add a `k6` service to `deploy/profiling/monitoring.json` under the profile
   `k6`: pinned `grafana/k6` image, `deploy/profiling/k6` mounted at `/scripts`
   and `deploy/profiling/.state` at `/state`, env
   `K6_PROMETHEUS_RW_SERVER_URL=http://victoriametrics:8428/api/v1/write`,
   `K6_PROMETHEUS_RW_TREND_STATS=p(50),p(95),p(99),min,max`,
   `K6_WEB_DASHBOARD=true`, `K6_WEB_DASHBOARD_EXPORT` per PRF-LOAD-002.
6. Add `load` to `deploy/profiling/Makefile` and `profiling-load` to the root
   `Makefile`: `SCENARIO` required, `RATE` and `DURATION` and the volume
   variables passed through as env, run with
   `docker compose ... --profile k6 run --rm k6 run --out experimental-prometheus-rw /scripts/scenarios/$(SCENARIO).ts`.
   It requires `.state/accounts.json`.
7. Add `profiling-k6-deps`, `profiling-k6-check-ready`, and
   `profiling-k6-check` to the root `Makefile` like the Playwright ones, wire
   them into `test-dependencies` and `test-static-ready`, and add any missing
   program to `dev/test-runner/Dockerfile`.

## Tests

- `make profiling-k6-check` passes.
- Local end-to-end check (not committed): seed the dev stack as T05's Notes
  describe, write an `accounts.json` for it, and run `seed-content` with small
  volumes against `http://sgp.api.vetchium.localhost` and
  `http://deu.api.vetchium.localhost`; zero failed checks. Record the result
  in the Notes.

## Checks

`make profiling-k6-check`, `make repository-json-check`, `make fmt`,
`git diff --check`.

## Acceptance

- `seed-content` creates same-region and cross-region content without
  failures.

## Carried over
