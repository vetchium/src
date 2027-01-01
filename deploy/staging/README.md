# Staging

One host runs every region, the coordinator, both global portals, and Mailpit
with Docker Compose from published images; nothing is built there.
Cloudflare Tunnel is the only ingress and the host publishes no ports.
Production is in [`../production/`](../production/README.md).

| Host | Serves |
| --- | --- |
| `vetchium.com` | Hub portal |
| `orgs.vetchium.com` | Orgs portal |
| `<region>-api.vetchium.com` | the region's Hub and Orgs APIs |
| `<region>-media.vetchium.com` | the region's signed media |
| `<region>-admin.vetchium.com` | the region's Admin portal |
| `staging-mail.vetchium.com` | Mailpit, which receives all staging mail |

Regional names are flat because Cloudflare's Universal SSL certificate covers
one subdomain level. Staging occupies production's portal hosts; production
needs them back before launch.

Cloudflare terminates TLS, so it sees API traffic, tokens included: staging
holds test data only.

## Layout

| Path | Holds |
| --- | --- |
| `Makefile` | `up`, `down`, `clean`, `secrets`, `tunnel`, `info`, `ai-models`; `make staging` at the repository root runs `up` |
| `compose.json` | project `vetchium-staging`: coordinator, portals, Mailpit, cloudflared |
| `region.json` | the template of each project `vetchium-staging-<region>` |
| `<region>/` | that region's `config.json` and `traefik.json` |
| `global-coordinator.json`, `country-table.json` | the coordinator configuration and the country table |
| `cloudflared.yml` | the tunnel's hostnames and their services |
| `admin.sql` | the statement that seeds each region's administrator |
| `.secrets/`, `.state/`, `.env` | generated secrets, derived files, and local settings; not in git |

## Images

`make publish` (repository root) pushes every image under the checked-out
commit (`git-<commit>`, refused with uncommitted changes) or `TAG`, and moves
`latest` to them. It includes `hub-ui-staging` and `orgs-ui-staging`, compiled
with the staging region tables.

## Host

- Linux or Docker Desktop, with Docker Compose v2, make, and OpenSSL; about
  8 GB of memory for Docker.
- Docker Model Runner, reachable from containers at
  `model-runner.docker.internal` as Docker Desktop provides, hosts every
  region's AI models; `make staging` pulls them. Elsewhere, point each
  model's `baseURL` in `staging/<region>/config.json` at the runner.
- `docker login ghcr.io` when the registry is private.
- Rotate container logs on Linux: `"log-driver": "local"` in
  `/etc/docker/daemon.json`.
- Networks use `10.232.0.0/16`, apart from the development and CI stacks'
  `10.231.0.0/16`; if that overlaps the host's networks, set
  `VETCHIUM_STAGING_NETWORK_OCTET` in `deploy/staging/.env` before the first
  deploy.

## Tunnel

`make staging` runs `make -C deploy/staging tunnel` first. The `tunnel` target
does these steps:

1. It checks that the tunnel in `.secrets/cloudflared_credentials.json` still
   exists, and replaces deleted-tunnel credentials.
2. Without credentials, it recovers those of the `vetchium-staging` tunnel.
   It creates that tunnel when it does not exist.
3. It routes every hostname in `cloudflared.yml` to the tunnel with
   `route dns --overwrite-dns`. It does this again when the tunnel or the
   hostnames change. When a record cannot be replaced, the target names the
   hostname and stops. Delete that record in the dashboard, then run it again.

The compose project reads the tunnel id from the credentials file.

Steps 2 and 3, and the check in step 1, need `cloudflared`
(`brew install cloudflared` on macOS) and its account certificate. When
`~/.cloudflared/cert.pem` is missing, the target runs
`cloudflared tunnel login`. Sign in and authorize the `vetchium.com` zone.
On a host without `cloudflared`, run `make -C deploy/staging tunnel`
elsewhere. Then copy `.secrets/cloudflared_credentials.json` and
`.secrets/cloudflared_routes` to the host.

| Variable | Notes |
| --- | --- |
| `CLOUDFLARE_TUNNEL_NAME` | Default `vetchium-staging`. |
| `TUNNEL_ORIGIN_CERT` | Account certificate; default `~/.cloudflared/cert.pem`. |

Delete `.secrets/cloudflared_routes` to route every hostname again, for
example after a DNS record was edited in the dashboard.

In the Cloudflare dashboard:

- Protect `staging-mail.vetchium.com` and each `<region>-admin.vetchium.com`
  with a Zero Trust Access application for the team. Mailpit also asks for
  user `staging` and the password in `.secrets/mailpit_ui_password`.
- Turn off Rocket Loader, Email Address Obfuscation, and every other feature
  that injects scripts; the portals' CSP blocks them.

## Deploy

```bash
make staging          # repository root; deploys latest, or TAG=<tag>
make staging-clean    # stops staging and deletes its data
```

`deploy/staging/Makefile` creates missing secrets in `.secrets/`. When the
Mailpit or an administrator password is missing, it takes one password from
`STAGING_PASSWORD` or a hidden prompt (empty input generates random ones) and
uses it for Mailpit and all four administrators; existing passwords stay. It
derives the coordinator's
identity digest key id, pulls every image, and starts project
`vetchium-staging` (coordinator, portals, Mailpit, cloudflared), then
`vetchium-staging-<region>` for each region. Each database is migrated before
its project is replaced; a failed migration leaves that project running. It
prints the deployed images' tag, then every staging URL, where the Mailpit
password is, and short notes on mail, signup, administrators, and data;
`make -C deploy/staging info` prints that summary again.

- Before it starts the coordinator, `make staging` runs `country-shards apply`
  and `check` with `country-table.json`. A failed check stops the deploy.
  `apply` never changes or removes a row.

- A staging database created before `country_shards` needs `make staging-clean`
  once: that release changes the first migration, which never runs again on an
  existing database.
- `.secrets/` and the Docker volumes belong together: the databases and object
  stores were initialized with those secrets. Back up or delete both; never
  delete `.secrets/` alone.
- `.secrets/` from before the `hub-article-images` bucket keep `seaweedfs`
  from starting. The S3 secrets are the one exception to the rule above: run
  `make -C deploy/staging down`, delete `.secrets/seaweed_s3_*`, then run
  `make staging`. The data stays.
- `make staging-clean` removes every project's containers, networks, and
  volumes, keeping `.secrets/` and the tunnel; the next `make staging` starts
  empty. Meanwhile Cloudflare answers every staging host with its
  tunnel-unreachable error page. `make -C deploy/staging down` stops staging
  and keeps the data.
- A PostgreSQL major-version change needs `make staging-clean`: the new image
  refuses the old data directory.
- Logs: `docker compose --project-name vetchium-staging-sgp logs -f hub-api`.
- After migrating each region, `make staging` creates `admin@<region>.test`
  with every permission and the password in `.secrets/<region>_admin_password`,
  unless that address already exists. Production keeps the manual
  [First administrator](../production/README.md#first-administrator) procedure: its Admin portals have
  no generated credential.
- Connect to a region's database with
  `docker compose --project-name vetchium-staging-<region> exec db psql -U vetchium_owner tenant_db`.
- `staging/<region>/config.json`, `staging/country-table.json`, and the
  staging region tables in `portal-ui`, `hub-ui`, and `orgs-ui` must agree;
  `TestPortalRegionTablesMatchCheckedInConfiguration` checks them.
