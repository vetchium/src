# T03 Deploy: Add the profiling Compose projects and configuration

## Requirements

PRF-ENV-002 to PRF-ENV-011, PRF-DEP-009, PRF-MON-001, PRF-MON-002

## Guides

`agent-guides/profiling.md`, `mesh-topology.md`, `federation.md`,
`object-storage.md`, `backend.md`, `writing.md`.

## Exemplars

- `deploy/staging/region.json` (tenant Compose template),
  `deploy/staging/compose.json` (coordinator part), `deploy/staging/Makefile`
  target `secrets` (which secret files exist and how they mount).
- `deploy/staging/sgp/config.json`, `deploy/staging/sgp/traefik.json`,
  `deploy/staging/global-coordinator.json`, `deploy/staging/signup-regions.json`,
  `deploy/staging/admin.sql`, `deploy/staging/.gitignore`.
- `docker-compose.json` services `victoriametrics` and `grafana` (images,
  digests, provisioning mounts) and `dev/observability/victoriametrics-scrape.yml`.
- `backend/internal/appconfig/config_test.go` ~line 800: tests that load the
  checked-in configs. `backend/internal/globalcoordinator/config_test.go`
  ~line 140: the staging template test.

## Steps

1. Add `deploy/profiling/.gitignore` with `.secrets/` and `.state/`.
2. Add `deploy/profiling/sgp/config.json` and `deploy/profiling/deu/config.json`
   from the staging ones: `env` `profiling`, no `ai` section,
   `objectStorage.mediaBaseURL` `http://@TENANT_IP@:8082` (the deploy target
   replaces `@TENANT_IP@`), `smtp` host `smtp-sink`, port 2525, `startTLS`
   `disabled` (credential files as T02's Carried over says),
   `allowSpecialUseDomains` and `trustReservedDomains` `true`,
   `globalCoordinator.baseURL` `https://global-coordinator.mesh.vetchium.com:8080`.
   Keep `publicBaseURL` values as staging has them.
3. Add `deploy/profiling/signup-regions.json` with only `sgp` and `deu`, signup
   flags agreeing with the configs, and `deploy/profiling/global-coordinator.json`
   from the staging one with `env` `profiling` (keep the identity digest key id
   placeholder; the deploy target replaces it as staging's Makefile does).
4. Add `deploy/profiling/traefik.json`, one file for both tenants: entry points
   `web` (:80), `admin` (:8081), `media` (:8082), `metrics` (:8080 internal,
   published as 9469). Routers as staging's with `PathPrefix` rules only.
5. Add `deploy/profiling/region.json`, a Compose file for one tenant host,
   project `vetchium-profiling`. Read every per-host value from a `.env` file
   the deploy target writes: `TENANT`, `REGISTRY`, `TAG`, `SGP_IP`, `DEU_IP`,
   `GLOBAL_IP`, and the PostgreSQL settings of PRF-ENV-009 (`PG_SHARED_BUFFERS`,
   `PG_EFFECTIVE_CACHE_SIZE`, `PG_MAINTENANCE_WORK_MEM`, `PG_WORK_MEM`,
   `PG_MAX_WORKER_PROCESSES`). Services per PRF-ENV-003; no `deploy.resources`
   limits; `db` publishes `127.0.0.1:5432`; `mesh-api` publishes 8443; metrics
   ports per PRF-ENV-008; `extra_hosts` per PRF-ENV-007 on every Vetchium
   service; secrets from `./secrets/<name>` files; config files from
   `./config.json`, `./traefik.json`, `./signup-regions.json`. Add a one-shot
   `migrate` service under the profile `migrate`.
6. Add `deploy/profiling/global.json` for the global host per PRF-ENV-004, same
   rules, with a `global-migrate` one-shot under the profile `migrate`.
7. Exporters, pinned by version and digest
   (`docker buildx imagetools inspect <image>:<version>` gives the digest):
   `prom/node-exporter` (host PID, root filesystem read-only at `/host`),
   `gcr.io/cadvisor/cadvisor` (the documented read-only mounts, port 8080
   published as 9200), `prometheuscommunity/postgres-exporter` with
   `--collector.stat_statements`, reading the database password from a secret.
8. Add `deploy/profiling/monitoring.json` for the control host, project
   `vetchium-profiling-monitoring`: VictoriaMetrics (`127.0.0.1:28428`) and
   Grafana (`127.0.0.1:28090`, anonymous Viewer, provisioning from
   `deploy/profiling/monitoring/grafana/` plus the dev dashboard file mounted
   read-only). The scrape config comes from `./.state/scrape.yml`.
9. Add `deploy/profiling/monitoring/scrape.yml.template` with `@SGP_IP@`,
   `@DEU_IP@`, `@GLOBAL_IP@` placeholders, the dev job names, and the `tenant`
   label per PRF-MON-002. Add jobs `node`, `cadvisor`, `postgres`, `smtp-sink`.
10. Add a Go test in `backend/internal/appconfig` that loads each
    `deploy/profiling/*/config.json` after replacing `@TENANT_IP@` with
    `192.0.2.10`, and a coordinator test for `deploy/profiling/global-coordinator.json`
    like the staging template test.

## Tests

- The two config tests of step 10.
- `docker compose -f deploy/profiling/region.json --env-file <sample> config`,
  the same for `global.json` and `monitoring.json`, succeed with a sample
  `.env` in the scratch directory.

## Checks

`cd backend && go test ./internal/appconfig/... ./internal/globalcoordinator/...`,
`make repository-json-check`, `make fmt`, `git diff --check`.

## Acceptance

- Every file of PRF-ENV-003, PRF-ENV-004, and PRF-MON-001 exists and renders.
- No secret, IP, or host-specific value is checked in.

## Carried over
- T02: smtp credential files are optional in appconfig (both set or both empty; credentials need startTLS required), so mount no dummy credential files and omit usernameFile/passwordFile. smtp-sink has HEALTHCHECK NONE, listens on SMTP_SINK_LISTEN_ADDRESS (default :2525), serves metrics on METRICS_LISTEN_ADDRESS.
