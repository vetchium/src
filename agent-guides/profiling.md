# Profiling

Applies to the profiling environment: `deploy/profiling/`,
`backend/cmd/profiling-seed`, `backend/cmd/profiling-sizing`,
`backend/cmd/smtp-sink`, the k6 scenarios, and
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
  Tenant IDs are `sgp` and `deu`. Each host has one IPv4 address that the
  control host and the other hosts reach. Assume nothing else: a host can be a
  local virtual machine or a remote server at any provider, reached only over
  SSH and its published ports.
- **PRF-ENV-003** A tenant host runs `traefik`, `db`, `seaweedfs`,
  `admin-api`, `admin-ui`, `hub-api`, `orgs-api`, `mesh-api`, `workers`,
  `smtp-sink`, `node-exporter`, `cadvisor`, and `postgres-exporter`. No
  `mcp-server`, no AI models (the config has no `ai` section), no Hub or Orgs
  portal.
- **PRF-ENV-004** The global host runs `global-coordinator`, `global-db`,
  `node-exporter`, `cadvisor`, and `postgres-exporter`.
- **PRF-ENV-005** Vetchium images are `$(REGISTRY)/<name>:$(TAG)`, default
  `ghcr.io/vetchium` and `latest`. Pin every third-party image by version and
  digest. `cadvisor` is `ghcr.io/google/cadvisor` v0.54 or later: older
  releases export no container on Docker's containerd image store, the default
  of Docker 29.
- **PRF-ENV-006** Ingress is plain HTTP by IP. Tenant Traefik serves
  `/api/hub/` and `/api/orgs/` on port 80, the Admin portal and its `/api` on
  `127.0.0.1:8081` (reached through an SSH tunnel), and signed media on 8082.
  Routes match staging's `traefik.json` without `Host` rules.
  `objectStorage.mediaBaseURL` is `http://<tenant-ip>:8082`.
- **PRF-ENV-007** Each `mesh-api` publishes 8443. The coordinator publishes
  8080. `extra_hosts` maps `sgp.mesh.vetchium.com`, `deu.mesh.vetchium.com`,
  and `global-coordinator.mesh.vetchium.com` to the host IPs on every host.
  `dev/generate-mesh-pki.sh` makes the certificates. Never change a host
  firewall.
- **PRF-ENV-008** Every Go service sets `METRICS_LISTEN_ADDRESS` and publishes
  its own host port: `hub-api` 9464, `orgs-api` 9465, `admin-api` 9466,
  `mesh-api` 9467, `workers` 9468, Traefik metrics 9469, `smtp-sink` 9470,
  `global-coordinator` 9464. Exporters: `node-exporter` 9100 (host
  networking, so it reports the host), `cadvisor` 9200, `postgres-exporter`
  9187.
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

- **PRF-DEP-001** `make profiling GLOBAL_IP=… SGP_IP=… DEU_IP=…` deploys the
  hosts once and runs the selected sizings on them (PRF-SIZ-008). The
  profiling commands are `make profiling`, `make profiling-clean`, and, after a
  deploy, `make -C deploy/profiling contention` (PRF-LOAD-015). The seeder, the
  load, and `info` are internal goals of `deploy/profiling/Makefile`.
  Optional: `VMSIZING`, `VMSIZING_FILE`, `LOAD_HOSTS`, `TAG` (default `latest`),
  `REGISTRY`, `PROFILING_SSH_USER` (default
  `$USER`), `PROFILING_SSH_OPTS` (extra `ssh` options for every host and load
  host), `PROFILING_REMOTE_DIR` (default `vetchium-profiling`, one directory
  name under the SSH user's home), and `PROFILING_RUN` (default the UTC time of
  the deploy, `[A-Za-z0-9_-][A-Za-z0-9._-]*`, checked before any goal runs).
  Every `ssh` call runs in batch mode with `PROFILING_SSH_OPTS`. The targets
  reject quotes, `$`, `\`, `` ` ``, `%`, and `#` in it, because the shell,
  `load.sh`, `hosts.env`, and `info` read it in different ways; such options go
  in `~/.ssh/config`.
- **PRF-DEP-002** Every deploy starts the hosts from scratch. It regenerates
  `deploy/profiling/.secrets/` and `deploy/profiling/.state/`, removes every
  container, volume, and network with the label
  `com.docker.compose.project=vetchium-profiling` on each host
  (`reset-project.sh`), then deploys global, then `sgp` and `deu`. The
  monitoring volume and `deploy/profiling/reports/` stay, so runs stay
  comparable across deploys.
- **PRF-DEP-003** A host needs Docker Engine and Compose v2 that the SSH user
  runs without sudo, with the data root `/var/lib/docker` and support for
  `no-new-privileges`, which rules out the Ubuntu snap. Its clock must be
  within 30 s of the control host's, because a run's certificates start when
  they are made. Before it changes any host, the target checks SSH (printing
  its error), the clock offset, both commands, the data root, and a
  `no-new-privileges` container, and stops with a message. It installs
  nothing.
- **PRF-DEP-004** The target copies each host's files over SSH with
  `tar --no-xattrs` into `PROFILING_REMOTE_DIR`. Secret files are mode 0600
  on the control host. On a host they sit in a 0700 `secrets/` directory with
  mode 0644, because Compose bind-mounts each with its host mode and the
  services run as unprivileged users. Every other file, such as the
  configuration and the bind-mounted scripts and SQL, is mode 0644, so the
  control host's umask never reaches a host. `.env` is mode 0600.
- **PRF-DEP-005** The `migrate` and `global-migrate` images run before the
  application services start, then `country-shards apply` and `check` on the
  global host (CS-TAB-003). A failure of any of them stops the target.
- **PRF-DEP-006** After migration, each tenant gets `admin@<tenant>.test` with
  every Admin permission, as staging's `admin.sql` does. The password is in
  `deploy/profiling/.secrets/admin_password`.
- **PRF-DEP-007** The target then starts or recreates the local Compose project
  `vetchium-profiling-monitoring`: VictoriaMetrics on `127.0.0.1:28428` and
  Grafana on `127.0.0.1:28090`. It never removes the VictoriaMetrics volume.
- **PRF-DEP-008** The run ends by printing the report header and path, then
  what the `info` goal prints: the run, every URL, the Admin portal SSH tunnels
  (local ports 18081 for `sgp` and 18082 for `deu`, because the portal needs a
  secure context), and where each credential is. The environment stays up.
  `make profiling-clean` removes the profiling projects, volumes, and files on the
  three hosts, the k6 container and directory on `LOAD_HOSTS`, and the local
  monitoring project with its volume. It keeps `reports/`.
- **PRF-DEP-009** `deploy/profiling/.secrets/`, `deploy/profiling/.state/`,
  and `deploy/profiling/reports/` are ignored by git.
- **PRF-DEP-010** `render` writes `.state/hosts.env` with `?=` defaults for the
  three addresses, `PROFILING_SSH_USER`, `PROFILING_SSH_OPTS`,
  `PROFILING_REMOTE_DIR`, and `PROFILING_RUN`. The profiling Makefile includes
  it before its own defaults, so later targets need no arguments and the
  command line or the environment still overrides each value. A run that
  includes `render` skips it, so a deploy to other hosts never reuses the
  previous SSH settings.
- **PRF-DEP-011** Each deploy writes `deploy/profiling/reports/<run>/run.env`
  (run name, start time, registry, tag, addresses) and
  `images-<host>.txt` (the tag and digest of every image each host pulled).
  A deploy stops before any goal runs when `reports/<run>/` exists, so two
  deploys never share a run name and a refused deploy keeps the running
  environment's secrets.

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
- **PRF-SEED-005** `HUB_USERS` (default 1000), `ORGS` (default 20), and
  `ORG_USERS` per Org (default 5) are target totals per region. The seeder
  finds the seeded accounts each tenant and the global database already hold
  and inserts only the missing ones. It exits non-zero, naming the region and
  count, before any write when a database holds more than a target, holds
  numbers other than 1..n, has a tenant and global count that differ, or holds
  an Org whose user count is not `ORG_USERS`. The same totals again insert
  nothing. A user who accepted a seeded invitation is not counted. Hub user
  `n` of region `r`
  has handle `prf<r>00-<n>` (`<n>` as 11 digits, because the handle shape
  is 8 characters, a hyphen, and 11 characters) and email
  `user<n>@<r>.profiling.test`. Org `n`
  has domain `org<n>.<r>.profiling.test`; its users are
  `user<m>@org<n>.<r>.profiling.test`.
- **PRF-SEED-006** Hub users take the highest offered Hub plan. Orgs take the
  highest offered Org plan with enough seats for `ORG_USERS`. Every Org user
  holds every Org role. Plan limits must not cap the load.
- **PRF-SEED-007** Each seeded Hub user and Org user gets one remembered
  session that expires after 365 days. The token is the HMAC-SHA256, keyed by
  `deploy/profiling/.secrets/profiling_session_key`, of region, kind (`hub` or
  `org`), account number, and Org user number, in hex: the 64-character shape
  the login API issues. The row stores its SHA-256. Each run writes
  `deploy/profiling/.state/accounts.json` with the shared password, each
  region's base URLs, Hub users (handle, token), and Orgs (domain, users with
  email and token; the invitation tokens of each region's Org 1) for every
  account, old and new.
- **PRF-SEED-008** The `seed` goal runs the seeder on the control host
  through SSH local forwards to each host's PostgreSQL, which binds
  `127.0.0.1:5432` only.
- **PRF-SEED-009** The seeded accounts of each tenant use two country shard
  numbers: `sgp` SG and MY, `deu` DE and AT. Account `n` takes the first country when `n` is odd and
  the second when it is even, and one transaction writes one number. The
  deploy's `country-shards apply` comes first. The services create the key of
  each number (CS-KEY-001); the seeder writes none.
- **PRF-SEED-010** Each tenant's `account_country_shards` gets the number of
  every seeded Hub user and Org of the other tenant, as a directory lookup
  would leave it.
- **PRF-SEED-011** Org 1 of each region has 100 pending invitations,
  `invitee<m>@org1.<r>.profiling.test`, sent by its first user, with no
  permission and no email.

## Load

- **PRF-LOAD-001** k6 scenarios are TypeScript in `deploy/profiling/k6/`,
  typed with `@types/k6` and type-only imports from the TypeSpec TypeScript
  companions. `make profiling-k6-check` type-checks them and runs in
  `make test`.
- **PRF-LOAD-002** `deploy/profiling/load.sh` runs k6 from the `grafana/k6`
  image it pins, read-only, with `no-new-privileges`. k6 writes to
  VictoriaMetrics with `experimental-prometheus-rw` and trend stats `p(50)`,
  `p(95)`, `p(99)`, `min`, and `max`, tags every metric with `run`, `load_host`,
  and `sizing`, and exports the k6 web dashboard report to
  `deploy/profiling/reports/<run>/<scenario>-<sizing>-<UTC time>.html`. Without
  `LOAD_HOSTS`, k6 runs on the control host on the monitoring network with
  `load_host=control`, and mounts only `accounts.json` from `.state/`.
- **PRF-LOAD-003** The `sizings` goal runs `load.sh` for `seed-orgs`,
  `seed-hub`, `seed-pipeline`, and `mixed` of one sizing. Its variables, all
  from `profiling-sizing env`: `SIZING`, `RATE`, `WARMUP`, `HOLD`, `SEED_VUS`,
  `PREV_HUB_USERS`, `PREV_ORGS`, `OPENINGS_PER_ORG`, `POSTS_PER_USER`,
  `FOLLOWS_PER_USER`, and `APPLICATIONS_PER_USER`. `mixed` uses
  `ramping-arrival-rate`: it ramps from 0 to `RATE` over `WARMUP`, then holds
  for `HOLD`. Each share has `preAllocatedVUs` max(10, its rate per second)
  and `maxVUs` max(100, 20 x its rate per second), so k6 drops iterations only
  when answers take about 20 s.
- **PRF-LOAD-004** Every request carries the tags `name` (the operation path),
  `region`, and `cross_region` (`true` when the caller's home region differs
  from the target's).
- **PRF-LOAD-005** The content phases create content through the APIs for the
  accounts the sizing adds: Hub users `PREV_HUB_USERS`+1 to the end of
  `accounts.json`, and Orgs `PREV_ORGS`+1 to the end. Orgs create and publish
  Openings; Hub users follow, post, reply, and apply; Org users of the new Orgs
  move candidacies through stages, schedule interviews, and make offers.
  Follows and applications may target any account or Opening, and 30% cross
  regions. `OPENINGS_PER_ORG`, `POSTS_PER_USER`, `FOLLOWS_PER_USER`, and
  `APPLICATIONS_PER_USER` set the volume. Three k6 runs make the phases, in
  order: `seed-orgs` (one iteration for each new Org), `seed-hub` (each new Hub
  user), and `seed-pipeline` (each user of a new Org). Each is one
  `shared-iterations` scenario on `SEED_VUS` VUs with `maxDuration` `6h`; no
  work runs in `setup()` or `teardown()`. Thresholds: `checks` `rate==1` and
  `iterations` `count>=` the phase's iterations, because an iteration that
  `maxDuration` cuts short is not counted. k6 exit 99 makes the sizing `fail`
  (PRF-SIZ-005).
- **PRF-LOAD-006** The Timeline workload of `mixed`: read the Timeline feed 80%,
  post 10%, reply 5%, follow 5%.
- **PRF-LOAD-007** The Openings workload of `mixed`: list or search Openings
  60%, view one 30%, apply 10%. A search covers every region; 30% of list
  requests target the other region, and a view or apply goes to the Opening's.
- **PRF-LOAD-008** The pipeline workload of `mixed`: Org users list
  applications, view a candidacy, move it to the next stage, schedule an
  interview, and make an offer. An iteration that finds no application to move
  counts `pipeline_empty` and ends. A stale application version (409) is not a
  failure.
- **PRF-LOAD-009** `mixed` runs the Timeline, Openings, and pipeline workloads
  together at 60%, 30%, and 10% of `RATE`. Its `setup()` logs
  `PROFILING_HOLD_START=<unix>` and `PROFILING_HOLD_END=<unix>`, `WARMUP` and
  `HOLD` after the start of the scenarios. The Timeline, Openings, and
  pipeline workloads run only inside `mixed`.
- **PRF-LOAD-015** `contention` runs the pairs of `docs/query-locking.md`
  section 5 at fixed rates a minute for `HOLD` (default 5m) in one region,
  `CONTENTION_REGION` (default the first): 120 applications to one Opening, 6
  new Openings of its Org, 120 chat requests to one agency, 30 sign-ins with a
  second factor, 6 posts of an author with 100 followers, and 12 invitation
  acceptances. It also runs 12 sign-in lookups and 60 Opening searches of each
  kind: fixed filters, answered for the other tenants from the cache, and a
  keyword, which asks them. Its `setup()` builds the Listing, the engagement,
  the Opening, the second factors of the last 20 Hub users, and the follows.
  Those 20 lose their seeded sessions and the invitations are used, so
  `make -C deploy/profiling contention` runs it once, after the last sizing of a
  deploy. No verdict reads it.
- **PRF-LOAD-010** Thresholds report `http_req_failed` below 1% and
  `http_req_duration` `p(99)` below 1000 ms without aborting the run. A crossed
  threshold makes k6 exit 99; the run for `mixed` goes on and the evaluator
  decides (PRF-SIZ-005). The pass criteria are those of `vmsizing.json`.
- **PRF-LOAD-011** For `mixed`, `load.sh` samples each load host's CPU every 20
  s with `docker run --rm --entrypoint cat <k6 image> /proc/stat` (`control` on
  the control host). It reads the hold from the logs: the latest start and the
  earliest end of any instance. It writes `<RESULT_DIR>/hold.env`
  (`HOLD_START`, `HOLD_END`) and `<RESULT_DIR>/load-cpu.txt` (PRF-SIZ-006: the
  busy ratio between the first and last sample taken inside
  [`HOLD_START`, `HOLD_END`]), and fails when it finds no hold or fewer than
  two samples there.
- **PRF-LOAD-012** `LOAD_HOSTS='<host> …'` runs k6 on those machines. Each
  needs Docker, the SSH access of PRF-DEP-001, and SSH TCP forwarding. A host
  may appear once. Before any host receives a token, the runner checks each
  one: SSH, a clock within 30 s of the control host's (the hold times come
  from the load hosts, the CPU sample times from the control host), the
  reverse forward, and the k6 image with `no-new-privileges`.
  It copies only `k6/lib/`, `k6/scenarios/`, and `accounts.json` into
  `~/<PROFILING_REMOTE_DIR>-load` (mode 0700). Host `i` of `N` runs execution
  segment `i-1/N:i/N` in the container `vetchium-profiling-k6`, so `RATE` is
  the total. Each sends its metrics through `ssh -R 28428:127.0.0.1:28428` to
  VictoriaMetrics, so the control host opens no port. Each writes
  `<scenario>-<sizing>-<time>-<host>.html` and `.log`. A content phase runs
  on the first load host only, because its `iterations` threshold counts one
  instance.
- **PRF-LOAD-013** When the run ends, fails, or stops on `INT`, `TERM`, or
  `HUP`, the runner stops its CPU samplers, then removes the container and the
  directory on every load host, because the directory holds session tokens and
  a k6 that lost its SSH session keeps loading the hosts without sending
  metrics.
- **PRF-LOAD-014** `load.sh` exits 0 when every k6 exited 0, 99 when every k6
  exited 0 or 99 and one exited 99 (a crossed threshold), and 3 for any other
  k6 status (a crash, an OOM kill, a lost SSH session) and for any failure of
  its own.

## VM sizings

A sizing is one size of accounts, content, and traffic. Never call it a
"tier": Hub and Org plans own that word.

- **PRF-SIZ-001** `deploy/profiling/vmsizing.json` holds `criteria` and the
  `sizings` array, smallest first. Counts are per region, except `rate`, which
  is total iterations per second. The default sizings are `xs`, `s`, `m`, `l`,
  and `xl`: 500, 2,000, 8,000, 32,000, and 128,000 Hub users; 10, 40, 160, 640,
  and 2,560 Orgs; `rate` 25, 100, 400, 1,600, and 6,400; `seedVUs` 10, 20, 40,
  80, and 160. Every sizing has 5 users for each Org, 10 Openings for each Org,
  3 posts, 10 follows, and 2 applications for each Hub user, `warmup` `2m`, and
  `hold` `10m`. The default criteria: `maxServerErrorRatio`,
  `maxUnexpectedResponseRatio`, and `maxConnectionErrorRatio` 0.001,
  `maxP99Milliseconds` 1000, `maxDroppedIterationRatio` 0.01, and
  `maxLoadHostCpuRatio` 0.85. `VMSIZING_FILE` selects another file.
- **PRF-SIZ-002** `go run ./cmd/profiling-sizing check --file F [--select
  a,b] [--config-dir D]` validates the file and the selection before any host
  changes, and prints the selected names in file order (the first sizing when
  `--select` is empty). It names the sizing and the field in each message and
  exits 2 on an invalid file or an unknown name. Rules:
  - names are unique and match `[a-z0-9-]+`;
  - every count is a positive integer;
  - every duration matches `^\d+(ms|s|m|h)$`, the form `k6/lib/env.ts`
    accepts, and is positive; `hold` is at least `1m`, so the CPU sampler of
    PRF-LOAD-011 takes two samples inside it;
  - `orgUsers` is the same in every sizing, because the seeder refuses Orgs of
    another size (PRF-SEED-005);
  - with `--config-dir`, an Org plan that `D/sgp/config.json` and
    `D/deu/config.json` offer has a seat for each Org user (PRF-SEED-006);
  - `hubUsers`, `orgs`, and `rate` strictly increase from one sizing to the
    next, because each sizing's data contains the previous one's;
  - seeded posts plus measured posts for each Hub user stay within 100
    (PST-POS-003), and follows within 200 (PST-FOL-004). The measured count
    is `rate` x (`warmup` + `hold`) seconds x 0.06 (posts) or 0.03 (follows),
    divided by the Hub users of both regions;
  - every criteria ratio is above 0 and at most 1, and `maxP99Milliseconds` is
    positive.
- **PRF-SIZ-003** `env --file F --select a,b --name m` prints `HUB_USERS`,
  `ORGS`, `ORG_USERS`, `OPENINGS_PER_ORG`, `POSTS_PER_USER`,
  `FOLLOWS_PER_USER`, `APPLICATIONS_PER_USER`, `SEED_VUS`, `RATE`, `WARMUP`,
  `HOLD`, `PREV_HUB_USERS`, and `PREV_ORGS` as `NAME=value` lines. `PREV_*` come
  from the previous sizing in the selection, and are 0 for the first, so
  the content phases create content only for the accounts the sizing adds.
- **PRF-SIZ-004** `evaluate` queries VictoriaMetrics' Prometheus API at the
  hold end over `[<hold seconds>s]`, with subqueries sampled every 30 s for
  peaks. Scraped series filter by `run`; k6 series by `run` and `sizing`. It
  exits 0 for pass, 10 for fail, 11 for inconclusive, and any other code for a
  tool error. A missing series never passes a sizing: before it decides, it
  needs k6 requests, k6 iterations plus drops of at least
  (1 - `maxDroppedIterationRatio`) x `rate` x the hold seconds (fewer means lost
  metrics), Traefik requests above 0 for `sgp` and `deu`, the Traefik `web`
  latency histogram, `node_vmstat_oom_kill` of the three hosts,
  `workers_job_interval_seconds` of both tenants (absent when the images
  predate the workers metrics), and both container snapshots with lines for
  the three hosts. Otherwise it is a tool error that names each missing item.
- **PRF-SIZ-005** The verdict follows these rules in order:
  1. `fail` with the reason "failed while creating content" when
     `--seed-content-ok` is `false`. No metric criteria run.
  2. `fail` on any server-side criterion: the Traefik 5xx ratio of all
     tenants, or of any one tenant, above `maxServerErrorRatio`; the
     unexpected answer ratio (`k6_http_reqs_total` with
     `expected_response="false"` and `status!="0"`, over all k6 requests)
     above `maxUnexpectedResponseRatio`; the p99 latency at the gateway,
     `histogram_quantile(0.99, sum by (le)
     (increase(traefik_entrypoint_request_duration_seconds_bucket{entrypoint="web"}[<hold>])))`,
     above `maxP99Milliseconds`; a container with a higher `restartCount`,
     `oomKilled` true, or a status other than `running`; a kernel OOM kill
     (`node_vmstat_oom_kill`); a worker job with any `result="error"` run, a
     p95 run time above its interval, or no completed run in the hold while
     its interval is shorter than the hold. The `migrate` and `global-migrate`
     containers are one-shot (`restart: "no"`) and are excluded by name.
  3. `inconclusive` when a load host's CPU averaged above
     `maxLoadHostCpuRatio`. The load generators distort the client-side
     figures, so the report tells the reader to add `LOAD_HOSTS`.
  4. `fail` when the connection error ratio (`k6_http_reqs_total` with
     `status="0"`) is above `maxConnectionErrorRatio`, or k6 dropped more than
     `maxDroppedIterationRatio` of the scheduled iterations
     (`k6_dropped_iterations_total` over iterations plus drops): the servers
     answered too slowly for k6 to keep the rate.
  5. `pass` otherwise.
  `k6/lib/client.ts` marks every status a call accepts, such as a 409 for a
  stale version, as an expected response.
- **PRF-SIZ-006** The container snapshot has one line for each container,
  `<host> <name> <status> <restartCount> <oomKilled>`. The load CPU file has
  one line for each load host, `<load_host> <busy ratio 0..1>` (`control` when
  k6 runs on the control host).
- **PRF-SIZ-007** `evaluate` keeps `deploy/profiling/reports/<run>/report.json`
  with every sizing evaluated in the run, and regenerates `report.md` from it.
  The header holds the run, the image tag (`TAG` of `run.env`), each host's CPUs
  and memory from node-exporter, the load hosts, and "Highest sizing carried:
  <name>" or "none". Each sizing section holds the verdict and reasons, every
  criterion with its measured value and limit, the seeding times, the Go
  services' server p99 and the slowest operation's k6 p99 (information only),
  k6 requests, iterations, drops, and peak active VUs against initialized VUs
  (`k6_vus`, `k6_vus_max`), the worker jobs with their runs, and the headroom
  during the hold: CPU, memory, disk busy ratio, free space on the filesystem
  that holds `/var/lib/docker` (the longest of the mount points `/`, `/var`,
  `/var/lib`, and `/var/lib/docker` that node-exporter reports), PostgreSQL
  connections against `max_connections`, network, Traefik open connections,
  the top 5 containers of each host by CPU and by memory, response bytes for
  each request and the egress for 30 days, and the resource closest to its
  limit (CPU, memory, disk busy, filesystem, or PostgreSQL connections). Byte
  rates below 1 MiB/s print in KiB/s. Grafana links open the four profiling
  dashboards on the hold's time range.

- **PRF-SIZ-008** `make profiling` runs these steps in order, and no host
  changes before the first two: `profiling-sizing check`, `make sqlc` (the
  seeder needs its generated code), then check-hosts, secrets, render, deploy,
  and monitoring. The `sizings` goal builds `profiling-sizing` first (`go run`
  turns every exit code into 1), copies the sizings file to
  `reports/<run>/vmsizing.json`, and reads only that copy for the rest of the
  run: `check --config-dir`, then each selected sizing in the file's order.
  For each sizing: `env` (captured, and a failure stops the run before
  `eval`), the container snapshot over SSH on the three hosts (`docker
  inspect` of every container labelled
  `com.docker.compose.project=vetchium-profiling`), the `seed` goal with the
  sizing's totals (timed), the three content phases (timed), `mixed` with
  `WARMUP` and `HOLD`, a 15 s wait for the last scrape, the second snapshot,
  and `evaluate` with `--tag` and `--load-hosts`. A content phase that exits
  99 skips the rest and records `--seed-content-ok false`; `mixed` exit 0 or
  99 goes to `evaluate`; any other `load.sh` status fails the run. The loop
  stops unless `evaluate` exits 0. Exit codes 10 and 11 are verdicts and the
  run still succeeds; any other code fails it. The run ends with the report
  header, the report path, and the `info` goal.

## Monitoring

- **PRF-MON-001** One monitoring stack runs on the control host:
  VictoriaMetrics and Grafana, with the images and digests of
  `docker-compose.json`. Nothing monitoring-related runs on the hosts except
  the exporters of PRF-ENV-008. VictoriaMetrics keeps 30 days, so compare
  runs within that window.
- **PRF-MON-002** VictoriaMetrics scrapes every metrics port of PRF-ENV-008
  every 10s. Each target carries `tenant` (`sgp`, `deu`, or `global`), `run`
  (`PROFILING_RUN`), and the job names of
  `dev/observability/victoriametrics-scrape.yml`.
- **PRF-MON-003** Grafana provisions
  `dev/observability/grafana/dashboards/vetchium.json` unchanged, plus
  `profiling-k6.json`, `profiling-hosts.json` (host and per-container CPU,
  memory, disk, and network), and `profiling-postgres.json` (connections,
  transactions, cache hit ratio, and the slowest statements from
  `pg_stat_statements`), and `profiling-gateway.json` (Traefik open
  connections, 502/503/504 answers, request and response bytes, and p95
  latency by entrypoint; worker job p95 run time against its interval and
  failed runs). The profiling Traefik sets `--metrics.prometheus.buckets` to
  5 ms to 10 s so its latency quantiles resolve. `workers_job_duration_seconds`
  buckets reach 3600 s. Grafana allows anonymous
  viewing on `127.0.0.1` only.

- **PRF-MON-004** `TestAuditTriggerCost` (`backend/internal/db`) measures the
  `audit_required` trigger on a 1,000-row fan-out commit against a scratch
  database. Run it with `VETCHIUM_BENCH=1 make test-go
  GOTESTFLAGS='-count=1 -run TestAuditTriggerCost -v'`; `make test` skips it.

## Out of scope

TLS, DNS, the Hub and Orgs portals, AI models, dataset snapshots, firewall
changes, and creating the hosts.
