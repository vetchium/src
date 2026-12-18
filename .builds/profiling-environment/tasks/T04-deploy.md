# T04 Deploy: Add the profiling deploy targets

## Requirements

PRF-DEP-001 to PRF-DEP-008, PRF-ENV-009 (host-derived settings)

## Guides

`agent-guides/profiling.md`, `mesh-topology.md`, `writing.md`.

## Exemplars

- `deploy/staging/Makefile`: targets `secrets`, `up`, `info`, `clean`, the
  identity digest key id derivation, and the admin seeding with `admin.sql`.
- `deploy/production/Makefile`: migration with `GOOSE_DBSTRING` and
  `uri_encode`.
- `dev/generate-mesh-pki.sh`, `dev/generate-seaweed-s3-secrets.sh`.
- Root `Makefile` targets `staging` and `staging-clean`.

## Steps

1. Add `deploy/profiling/Makefile`. It must run on Linux and macOS control
   hosts: use `openssl dgst -sha256` instead of `sha256sum`, no `sed -i`, no
   GNU-only flags.
2. `secrets`: delete and recreate `.secrets/`; generate the mesh PKI with
   `dev/generate-mesh-pki.sh .secrets sgp deu`, SeaweedFS S3 secrets per
   tenant, database passwords, credential keys, mesh credentials, the identity
   digest key, `admin_password`, and `profiling_user_password` (any secret file
   the T03 Compose files mount). Mode 0600.
3. `render`: delete and recreate `.state/`. Per host, write
   `.state/<host>/` with its Compose file, `.env`, config files (replace
   `@TENANT_IP@` and the coordinator key id), `traefik.json`, and the
   `secrets/` it mounts. Read each host's memory and CPU count over SSH
   (`getconf _NPROCESSORS_ONLN`, `/proc/meminfo` `MemTotal`) and write the
   PRF-ENV-009 settings into its `.env`. Render `.state/scrape.yml`.
4. `check-hosts`: over SSH (`ssh -o BatchMode=yes`), require
   `docker version` and `docker compose version` to work without sudo on all
   three hosts; stop with the host and the failing command otherwise.
5. `deploy`: for each host, `tar` its `.state/<host>/` to
   `$(PROFILING_REMOTE_DIR)` over SSH, run
   `docker compose --project-name vetchium-profiling down --volumes --remove-orphans`,
   `pull`, start the database, wait for `pg_isready`, run the migrate profile,
   create the `pg_stat_statements` extension, then `up --detach --wait`.
   Global first, then `sgp` and `deu`. After migration, insert the tenant
   administrator with `deploy/staging/admin.sql` as staging does.
6. `monitoring`: `docker compose -f monitoring.json --project-name vetchium-profiling-monitoring up --detach --wait`
   on the control host, after `down --volumes`.
7. `info`: print the Hub and Orgs API base URLs, Admin portal URLs, Grafana and
   VictoriaMetrics URLs, and where each credential file is.
8. `clean`: `down --volumes --remove-orphans` on the three hosts, remove
   `$(PROFILING_REMOTE_DIR)`, stop the monitoring project with its volumes.
9. Root `Makefile`: add `profiling` (runs `check-hosts secrets render deploy
   monitoring info` in that order), `profiling-info`, and `profiling-clean`,
   each delegating with `$(MAKE) -C deploy/profiling`. Require `GLOBAL_IP`,
   `SGP_IP`, and `DEU_IP` for `profiling` and `profiling-clean` with a usage
   message. Add them to `.PHONY` with a comment above each target like the
   `staging` one.

## Tests

- `make -n profiling GLOBAL_IP=192.0.2.1 SGP_IP=192.0.2.2 DEU_IP=192.0.2.3`
  prints the expected order.
- `make -C deploy/profiling secrets` and a `render` with stubbed host facts
  (`PROFILING_HOST_MEMORY_KB`, `PROFILING_HOST_CPUS` overrides that skip SSH)
  produce files that `docker compose config` accepts.
- Without the IPs, `make profiling` prints the usage and fails.

## Checks

`make fmt`, `git diff --check`, `make repository-json-check`.

## Acceptance

- One command deploys three hosts from scratch, given SSH access.
- Real hosts are not available in this build: say so in the Notes.

## Carried over
- T03: Per-host Compose layout the target must create in PROFILING_REMOTE_DIR (all files flat): region.json or global.json (as `compose.json`-style `-f`), `.env`, `config.json` (from `<tenant>/config.json` with @TENANT_IP@ replaced), `traefik.json`, `signup-regions.json`, `global-coordinator.json` (global host only, digest key id placeholder SET_BY_MAKE_FROM_THE_IDENTITY_DIGEST_KEY replaced), `seaweedfs-entrypoint.sh` (from dev/seaweedfs-entrypoint.sh), `db-entrypoint.sh` (from db/bootstrap/entrypoint.sh), `db-init.sql` (from db/bootstrap/init.sql), and `secrets/<name>`.
- T03: Tenant secret names under `secrets/`: postgres_password, app_postgres_password, admin_credential_key, hub_credential_key, orgs_credential_key, mesh_credential, identity_digest_key, seaweed_s3_config, seaweed_s3_access_key, seaweed_s3_secret_key, mesh_ca_certificate, mesh_client_certificate, mesh_client_key, mesh_server_certificate, mesh_server_key (copy the per-tenant files of dev/generate-mesh-pki.sh and dev/generate-seaweed-s3-secrets.sh under these names). Global: global_postgres_password, global_app_postgres_password, mesh_ca_certificate, global_coordinator_tls_certificate, global_coordinator_tls_key, global_coordinator_health_certificate, global_coordinator_health_key.
- T03: `.env` keys per host: tenant host TENANT (unused by the Compose file but harmless), REGISTRY, TAG, SGP_IP, DEU_IP, GLOBAL_IP, PG_SHARED_BUFFERS, PG_EFFECTIVE_CACHE_SIZE, PG_MAINTENANCE_WORK_MEM, PG_WORK_MEM, PG_MAX_WORKER_PROCESSES, POSTGRES_PASSWORD (tenant owner password, used by the `migrate` service). Global host: same PG_*, GLOBAL_IP, SGP_IP, DEU_IP, and GLOBAL_POSTGRES_PASSWORD. Write `.env` mode 0600. Both PG postgres owner is `vetchium_owner`; databases `tenant_db` and `global_db`.
- T03: Migrations: `docker compose --profile migrate run --rm migrate` (tenant) and `... run --rm global-migrate` (global) after `up -d --wait db` / `global-db`. Compose project name is `vetchium-profiling` on every host. The control host monitoring project reads `.state/scrape.yml` (render `monitoring/scrape.yml.template`, replacing @SGP_IP@, @DEU_IP@, @GLOBAL_IP@) and is run with `docker compose -f deploy/profiling/monitoring.json`; its network is named `vetchium-profiling-monitoring`; Grafana mounts `monitoring/grafana/dashboards` (T07 adds files there).
- T03: Traefik uses the default `traefik` entry point on 8080 for ping and metrics (published as 9469). Tenant services share one non-internal `default` network per project. mesh-api, hub-api, orgs-api, admin-api, workers all `METRICS_LISTEN_ADDRESS=:9464` inside, published on the PRF-ENV-008 host ports. The Admin portal admin-ui has no extra_hosts.
