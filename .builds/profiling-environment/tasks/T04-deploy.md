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
