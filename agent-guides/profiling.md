# Profiling

Applies to the profiling environment: `deploy/profiling/`,
`backend/cmd/profiling-seed`, `backend/cmd/smtp-sink`, the k6 scenarios, and
the profiling monitoring stack. The runbook is
[`deploy/profiling/README.md`](../deploy/profiling/README.md).

The control host is the machine that runs `make`. Never call it a laptop in
code, targets, or text: it can be any Linux or macOS machine.

## Environment

- **PRF-ENV-001** Tenant config (`backend/internal/appconfig`) and coordinator
  config (`backend/internal/globalcoordinator`) accept `env: profiling`. No
  other code branches on it. The `mediaBaseURL` HTTPS check stays limited to
  production and staging, so profiling accepts `http://`.
- **PRF-ENV-002** Profiling runs on three hosts: global, `sgp`, and `deu`.
  Tenant IDs are `sgp` and `deu`.
- **PRF-ENV-003** A tenant host runs `traefik`, `db`, `seaweedfs`,
  `admin-api`, `admin-ui`, `hub-api`, `orgs-api`, `mesh-api`, `workers`,
  `smtp-sink`, `node-exporter`, `cadvisor`, and `postgres-exporter`. No
  `mcp-server`, no AI models (the config has no `ai` section), no Hub or Orgs
  portal.
- **PRF-ENV-004** The global host runs `global-coordinator`, `global-db`,
  `node-exporter`, `cadvisor`, and `postgres-exporter`.
- **PRF-ENV-005** Vetchium images are `$(REGISTRY)/<name>:$(TAG)`, default
  `ghcr.io/vetchium` and `latest`. Pin every third-party image by version and
  digest.
- **PRF-ENV-006** Ingress is plain HTTP by IP. Tenant Traefik serves
  `/api/hub/` and `/api/orgs/` on port 80, the Admin portal and its `/api` on
  8081, and signed media on 8082. Routes match staging's `traefik.json`
  without `Host` rules. `objectStorage.mediaBaseURL` is
  `http://<tenant-ip>:8082`.
- **PRF-ENV-007** Each `mesh-api` publishes 8443. The coordinator publishes
  8080. `extra_hosts` maps `sgp.mesh.vetchium.com`, `deu.mesh.vetchium.com`,
  and `global-coordinator.mesh.vetchium.com` to the host IPs on every host.
  `dev/generate-mesh-pki.sh` makes the certificates. Never change a host
  firewall.
- **PRF-ENV-008** Every Go service sets `METRICS_LISTEN_ADDRESS` and publishes
  its own host port: `hub-api` 9464, `orgs-api` 9465, `admin-api` 9466,
  `mesh-api` 9467, `workers` 9468, Traefik metrics 9469, `smtp-sink` 9470,
  `global-coordinator` 9464. Exporters: `node-exporter` 9100 (host networking, so it reports the host), `cadvisor`
  9200, `postgres-exporter` 9187.
- **PRF-ENV-009** No service has a memory or CPU limit. PostgreSQL settings
  derive from the host's memory and CPU count, read over SSH:
  `shared_buffers` 25% of memory, `effective_cache_size` 75%,
  `maintenance_work_mem` 5% capped at 2GB, `max_connections`
  max(200, 5 x CPUs + 20), `work_mem` memory / (4 x `max_connections`),
  `max_worker_processes` and `max_parallel_workers` the CPU count, and the
  database container's `shm_size` 1/8 of memory with a 1GB floor,
  `shared_preload_libraries=pg_stat_statements`,
  `pg_stat_statements.track=all`. Create the `pg_stat_statements` extension
  after migrations.
- **PRF-ENV-010** `smtp` points at `smtp-sink:2525` with `startTLS`
  `disabled`. `smtp-sink` accepts every message, drops it, and counts it in
  `smtp_sink_messages_total`.
- **PRF-ENV-011** `orgsAPIServer.allowSpecialUseDomains` and
  `orgDomainVerification.trustReservedDomains` are `true`.

## Deployment

- **PRF-DEP-001** `make profiling GLOBAL_IP=… SGP_IP=… DEU_IP=…` deploys.
  Optional: `TAG` (default `latest`), `REGISTRY`, `PROFILING_SSH_USER`
  (default `$USER`), `PROFILING_REMOTE_DIR` (default `vetchium-profiling`,
  relative to the SSH user's home).
- **PRF-DEP-002** Every run starts from scratch. It regenerates
  `deploy/profiling/.secrets/` and `deploy/profiling/.state/`, runs
  `docker compose down --volumes` for the profiling project on each host, then
  deploys global, then `sgp` and `deu`.
- **PRF-DEP-003** A host needs Docker Engine and Compose v2 that the SSH user
  runs without sudo. The target checks this and stops with a message. It
  installs nothing.
- **PRF-DEP-004** The target copies each host's files over SSH with `tar` into
  `PROFILING_REMOTE_DIR`. Secret files are mode 0600 on the control host. On a
  host they sit in a 0700 `secrets/` directory with mode 0644, because Compose
  bind-mounts each with its host mode and the services run as unprivileged
  users. Every other file, such as the configuration and the bind-mounted
  scripts and SQL, is mode 0644, so the control host's umask never reaches a
  host. `.env` is mode 0600.
- **PRF-DEP-005** The `migrate` and `global-migrate` images run before the
  application services start. A failed migration stops the target.
- **PRF-DEP-006** After migration, each tenant gets `admin@<tenant>.test` with
  every Admin permission, as staging's `admin.sql` does. The password is in
  `deploy/profiling/.secrets/admin_password`.
- **PRF-DEP-007** The target then starts the local Compose project
  `vetchium-profiling-monitoring`: VictoriaMetrics on `127.0.0.1:28428` and
  Grafana on `127.0.0.1:28090`.
- **PRF-DEP-008** `make profiling-info` prints every URL and where each
  credential is. `make profiling-clean` removes the profiling projects and
  volumes on the three hosts and the local monitoring project.
- **PRF-DEP-009** `deploy/profiling/.secrets/` and `deploy/profiling/.state/`
  are ignored by git.

## Seeding

- **PRF-SEED-001** `backend/cmd/profiling-seed` writes accounts straight into
  the tenant and global databases. It never calls an API and sends no mail.
- **PRF-SEED-002** It writes the rows that a completed Hub signup and a
  completed Org signup leave, in the tenant and the global databases: users,
  profiles, plans, roles, verified domains, handle and account-email claims,
  and email digests from `internal/identitydigest` with the profiling identity
  digest key. The APIs must treat seeded accounts as normal accounts.
- **PRF-SEED-003** All seeded users share one password. The seeder hashes it
  once with `internal/credentials` and stores it in
  `deploy/profiling/.secrets/profiling_user_password`.
- **PRF-SEED-004** Queries are sqlc. Tenant queries live in
  `backend/cmd/profiling-seed/queries/tenant/`, global ones in
  `backend/cmd/profiling-seed/queries/global/`. They generate into
  `backend/cmd/profiling-seed/internal/tenantdb/` and
  `backend/cmd/profiling-seed/internal/globaldb/`, which `make sqlc` empties
  and regenerates. Insert in batches of 1000 rows with `unnest` array
  parameters, one transaction per batch.
- **PRF-SEED-005** Sizes per region: `HUB_USERS` (default 1000), `ORGS`
  (default 20), `ORG_USERS` per Org (default 5). Hub user `n` of region `r`
  has handle `prf<r>00-<n>` (`<n>` as 11 digits, because the handle shape
  is 8 characters, a hyphen, and 11 characters) and email
  `user<n>@<r>.profiling.test`. Org `n`
  has domain `org<n>.<r>.profiling.test`; its users are
  `user<m>@org<n>.<r>.profiling.test`.
- **PRF-SEED-006** Hub users take the highest offered Hub plan. Orgs take the
  highest offered Org plan with enough seats for `ORG_USERS`. Every Org user
  holds every Org role. Plan limits must not cap the load.
- **PRF-SEED-007** Each seeded Hub user and Org user gets one remembered
  session that expires after 365 days. The token has the format the login
  API issues; the row stores its SHA-256. The seeder writes
  `deploy/profiling/.state/accounts.json` with each region's base URLs, Hub
  users (handle, token), and Orgs (domain, users with email and token).
- **PRF-SEED-008** `make profiling-seed` runs the seeder on the control host
  through SSH local forwards to each host's PostgreSQL, which binds
  `127.0.0.1:5432` only.

## Load

- **PRF-LOAD-001** k6 scenarios are TypeScript in `deploy/profiling/k6/`,
  typed with `@types/k6` and type-only imports from the TypeSpec TypeScript
  companions. `make profiling-k6-check` type-checks them and runs in
  `make test`.
- **PRF-LOAD-002** k6 runs from a pinned `grafana/k6` image on the monitoring
  project's network. It writes to VictoriaMetrics with
  `experimental-prometheus-rw` and trend stats `p(50)`, `p(95)`, `p(99)`, and
  exports the k6 web dashboard report to
  `deploy/profiling/.state/reports/<scenario>-<UTC time>.html`.
- **PRF-LOAD-003** `make profiling-load SCENARIO=<name>` runs a scenario.
  `RATE` (iterations per second, default 50) and `DURATION` (default `10m`)
  override its defaults. The load scenarios use `ramping-arrival-rate`: they
  ramp over the first 20% of `DURATION`, then hold.
- **PRF-LOAD-004** Every request carries the tags `name` (the operation path),
  `region`, and `cross_region` (`true` when the caller's home region differs
  from the target's).
- **PRF-LOAD-005** `seed-content` creates content through the APIs: Orgs
  create and publish Openings; Hub users follow, post, reply, and apply; Org
  users move candidacies through stages, schedule interviews, and make
  offers. 30% of follows and applications cross regions. `OPENINGS_PER_ORG`
  (10), `POSTS_PER_USER` (3), `FOLLOWS_PER_USER` (10), and
  `APPLICATIONS_PER_USER` (2) set the volume; `VUS` (20) sets the parallelism.
  The phases run in order: Orgs in `setup()`, Hub users in the scenario, Org
  users in `teardown()`. Run it once for each seeded dataset.
- **PRF-LOAD-006** `timeline`: read the Timeline feed 80%, post 10%, reply 5%,
  follow 5%.
- **PRF-LOAD-007** `openings`: list or search Openings 60%, view one 30%,
  apply 10%. 30% of the traffic targets the other region.
- **PRF-LOAD-008** `pipeline`: Org users list applications, view a candidacy,
  move it to the next stage, schedule an interview, and make an offer. An
  iteration that finds no application to move counts `pipeline_empty` and
  ends. A stale application version (409) is not a failure.
- **PRF-LOAD-009** `mixed` runs `timeline`, `openings`, and `pipeline`
  together at 60%, 30%, and 10% of `RATE`.
- **PRF-LOAD-010** Thresholds report `http_req_failed` below 1% and
  `http_req_duration` `p(99)` below 1000 ms without aborting the run.
- **PRF-LOAD-011** Before it starts, `make profiling-load` warns when the
  estimated posts per Hub user exceed 100 (PST-POS-003) or the follows exceed
  200 (PST-FOL-004), the rolling 24-hour limits that answer 429. The estimate is
  `RATE` x duration seconds x the scenario's share / the Hub users in
  `.state/accounts.json`. Shares: `timeline` posts 10% and follows 5%, `mixed`
  posts 6% and follows 3%, the others none.

## Monitoring

- **PRF-MON-001** One monitoring stack runs on the control host:
  VictoriaMetrics and Grafana, with the images and digests of
  `docker-compose.json`. Nothing monitoring-related runs on the hosts except
  the exporters of PRF-ENV-008.
- **PRF-MON-002** VictoriaMetrics scrapes every metrics port of PRF-ENV-008
  every 10s. Each target carries `tenant` (`sgp`, `deu`, or `global`) and the
  job names of `dev/observability/victoriametrics-scrape.yml`.
- **PRF-MON-003** Grafana provisions `dev/observability/grafana/dashboards/vetchium.json`
  unchanged, plus `profiling-k6.json`, `profiling-hosts.json` (host and
  per-container CPU, memory, disk, and network), and `profiling-postgres.json`
  (connections, transactions, cache hit ratio, and the slowest statements from
  `pg_stat_statements`). Grafana allows anonymous viewing on `127.0.0.1` only.

## Out of scope

TLS, DNS, the Hub and Orgs portals, AI models, dataset snapshots, firewall
changes, and creating the hosts.
