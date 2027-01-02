# Production deployment

One single-node Docker Swarm per region. A tenant stack runs PostgreSQL,
SeaweedFS (one container: master, volume, filer, S3 gateway), Traefik, the Admin portal,
`admin-api`, `hub-api`, `orgs-api`, `mesh-api`, `mcp-server`, and `workers`.
`global-coordinator/stack.json` is a separate singleton with its own
PostgreSQL. The Hub and Orgs portals are static sites on a static-file host
([Global portals](#global-portals)).

Images come from the registry; nothing is built here. `country-table.json` is
the country table, mounted into `global-coordinator`, `hub-api`, `orgs-api`,
and `workers`.

## Layout

Run every command in this directory, `deploy/production/`.

| Path | Holds |
| --- | --- |
| `Makefile`, `.env.example` | the deploy targets and the host's settings |
| `country-table.json` | the country table |
| `<region>/` | one region's Swarm stack, `config.json`, and `traefik.json` |
| `global-coordinator/` | the coordinator's Swarm stack and `config.json` |

Staging is in [`../staging/`](../staging/README.md). Development and CI use
`docker-compose.json`, `docker-compose-ci.json`, and `config/` at the
repository root.

## Order of a first deployment

1. [Deploy the coordinator](#deploy-the-coordinator). On an empty directory the
   deploy ends with a failed `check`; this is expected.
2. On the coordinator host, run `make country-shards-apply`, then
   `make country-shards-check`.
3. [Deploy each region](#deploy-a-region). `hub-api`, `orgs-api`, and
   `mesh-api` stay unhealthy until they have read the `country_shards` from the
   coordinator, so without steps 1 and 2 the deploy does not finish.
4. Publish the [global portals](#global-portals).

## Deploy a region

On the Linux host, after its [mesh firewall](#mesh-network) is in place:

```bash
cp .env.example .env && vi .env
make deploy REGION=sgp TAG=v1.2.3 IDENTITY_DIGEST_KEY_FILE=/path/to/identity_digest_key
```

The Makefile initializes Swarm and creates missing secrets: database
passwords, `<region>_admin_credential_key`, `<region>_orgs_credential_key`,
`<region>_mesh_credential`, and the three SeaweedFS S3 secrets. For a running
region it runs migrations before `docker stack deploy`; a failed migration
leaves the running stack untouched. A first deploy starts the stack and then
migrates it. Changing `config.json`, `traefik.json`, or `country-table.json`
rolls the services that mount it.

| Variable | Notes |
| --- | --- |
| `TAG` | Required, immutable; `latest` and `dev` are rejected. |
| `POSTGRES_USER`, `POSTGRES_DB` | Required for a region. |
| `ACME_EMAIL` | Required; Let's Encrypt contact for this region's certificates. |
| `IDENTITY_DIGEST_KEY_FILE` | Required on first deploy; see below. |
| `REGISTRY` | Default `ghcr.io/vetchium`. |
| `HTTP_PORT`, `HTTPS_PORT` | Default `80`, `443`. |
| `PGSSLMODE` | Default `disable` until PostgreSQL TLS is configured. |
| `MESH_API_PORT` | Default `8443`; the other region hosts and the coordinator only. |
| `MESH_CA_SECRET_NAME`, `MESH_*_SECRET_NAME` | Versioned names of the mesh certificate secrets. |
| `ADMIN_UI_DEFAULT_LANGUAGE` | `en-US`, `ta`, or `de-DE`. |

`HUB_UI_DEFAULT_LANGUAGE` and `ORGS_UI_DEFAULT_LANGUAGE` are obsolete; remove
them from `.env`.

## Deploy the coordinator

On its own host, for the first deployment, each new release, and each change of
`country-table.json`:

```bash
make deploy-global-coordinator TAG=v1.2.3 \
  GLOBAL_POSTGRES_USER=global_admin GLOBAL_POSTGRES_DB=global_db
```

The deploy ends by comparing the coordinator's country_shards with
`country-table.json` and fails when they differ. On a first deploy, and after
adding a country or a region to the table, add the missing rows, on the
coordinator host:

```bash
make country-shards-apply
make country-shards-check
```

`apply` only adds rows; it never changes or removes one, and the numbers it
assigns are permanent. A row that `check` reports as not in the table is not
removed by any command.

## Add a country or a region

A change to `country-table.json` adds a country, another tenant for a country,
or a region. Never remove a (country, tenant) pair or move it to another tenant:
no command changes or removes a row of the directory.

1. Make the same change in `portal-ui/src/regions/production.json`. A new region
   also needs its directory here, its entries in the Hub and Orgs portal region
   tables, a display name for its `location` in every portal and email locale,
   and its [mesh network](#mesh-network) items.
2. From the repository root, run the repository test:
   `(cd backend && go test ./internal/appconfig)`.
3. Deploy the coordinator with the new table. Its `check` fails on the missing
   rows.
4. On the coordinator host, run `make country-shards-apply`, then
   `make country-shards-check`.
5. Deploy every region, a new one included.
6. Publish the portals.

## Data countries

Each Hub user and Org has a data country, which decides the region that stores
the account.

- A region holds one `country_shard` for each country that the table gives it.
- Each region's `config.json` names the table (`countryTableFile`) and how often
  the APIs and workers read the numbers again (`countryShards.refreshTimer`).
- Each `traefik.json` limits the two account lookups that run before sign-in
  (`account-lookup-limit`). Keep the limit.
- A region's standby databases, PostgreSQL backups, and object backups stay in
  the country where the region is. The signup pages show that country.

## Mesh network

Region hosts and the coordinator talk over the public internet with mutual
TLS; there is no VPN. The deploy targets do not check the items below.

- **Static addresses:** every region host and the coordinator host.
- **DNS:** `<region>.mesh.vetchium.com` and
  `global-coordinator.mesh.vetchium.com` are A/AAAA records for their hosts.
- **Firewall:** a region host accepts `MESH_API_PORT` only from the other
  region hosts and the coordinator host. The coordinator host accepts
  `GLOBAL_COORDINATOR_PORT` only from the region hosts. Adding a region
  updates every host's allowlist.

## Secrets

- **Identity digest key.** `<region>_identity_digest_key` must be the same
  secret in every region; a different one silently stops global email
  uniqueness. It is created only from `IDENTITY_DIGEST_KEY_FILE`. The
  coordinator holds only its id: compute it and set `identityDigestKeyId` in
  `global-coordinator/config.json` before deploying or rotating (the
  placeholder is refused):

  ```bash
  secret=$(cat /path/to/identity_digest_key)
  root=$(printf 'vetchium-identity-digest-root\x00%s' "$secret" | openssl dgst -sha256 -binary | xxd -p -c 256)
  printf 'vetchium/identity-digest/key-id/v1' | \
    openssl dgst -sha256 -mac hmac -macopt hexkey:$root -binary | xxd -p -c 256 | cut -c1-16
  ```

- **SeaweedFS S3.** The gateway identity config and its access and secret keys
  are created together; a partial set stops deployment. Rotate all three
  together and roll `seaweedfs` and its clients (`admin-api`, `hub-api`,
  `mesh-api`, `orgs-api`, `workers`) at once. The identity grants the
  `hub-profile-pictures`,
  `org-logos`, `org-offer-letters`, and `hub-article-images` buckets; a region
  deployed before the last existed keeps its old grants, so rotate its S3
  secrets once before rolling an image that stores Article images. The
  SeaweedFS entrypoint refuses the old identity config, so `seaweedfs` does not
  start until the rotation.
- **Mesh certificates** (external): the CA bundle, the coordinator server and
  healthcheck key pairs, and a client and a server key pair per region's
  `mesh-api`. To rotate the CA: deploy a bundle with old and new CAs, roll leaf
  certificates one region at a time, then deploy the new-only bundle. Secrets
  are immutable, so use new versioned names each time.
- **Database passwords.** Changing a password secret does not change the role;
  rotate the PostgreSQL role and the secret as one operation.

## Configuration that must agree

- `hubAPIServer.signup.enabled` with the region's `hubSignupEnabled` in
  `country-table.json`, and `orgsAPIServer.signup.enabled` with
  `orgSignupEnabled`. The APIs refuse to start on a mismatch. Change both, and
  republish the portals, whose region table carries the same flags.
- `objectStorage.mediaBaseURL` with `VETCHIUM_MEDIA_ORIGIN` of `admin-ui` in
  the region's `stack.json`, which the Admin portal's CSP admits for images.
- `hubAPIServer.offeredPlans` and `objectStorage.mediaBaseURL` with the
  region's entry in `hub-ui/src/app/regions/production.json`; the country
  table with
  `portal-ui/src/regions/production.json`. The repository test
  `TestPortalRegionTablesMatchCheckedInConfiguration` checks this.
- `hubAPIServer.publicBaseURL` is `https://vetchium.com` and
  `orgsAPIServer.publicBaseURL` is `https://orgs.vetchium.com` in every region.
- Adding a Hub plan: migrate the database, deploy `hub-api` and `workers` from
  that release, then publish the Hub portal with the plan in its table.
- Payments are simulated in every environment, production included: anyone can
  take a paid plan without paying until a processor is integrated.

## Global portals

```bash
make portal-dist    # repository root; writes portal-dist/hub and portal-dist/orgs
```

Each directory has `_headers` (CSP, HSTS, immutable `/assets/`, `noindex` on
`/u/*` and `/org/*`) and `_redirects` (single-page fallback), in the format
Cloudflare Pages and Netlify read. The build fails if a development host leaks
into a bundle.

- **Static host:** two sites with custom domains `vetchium.com` and
  `orgs.vetchium.com`. Protect the account with hardware-key two-factor; its
  deploy token can change the code every Hub and Orgs user runs. Deploy only
  from CI on the protected default branch.
- **DNS (Gandi):** `vetchium.com` and `orgs.vetchium.com` point at the static
  host (the apex needs the provider's apex support; confirm first).
  `<region>.api.vetchium.com`, `media.<region>.vetchium.com`, and
  `admin.<region>.vetchium.com` are A/AAAA records for that region's host only,
  so its Traefik can answer the HTTP-01 challenge.
- **Firewall:** each region host accepts TCP 80 and 443 from anywhere; 80 stays
  open for renewals. Outbound UDP and TCP 53 from `dns_egress` to the
  configured `orgDomainVerification.resolverAddress`.
- **Release order:** deploy API additions to every region, then publish the
  portals that use them; remove old API behavior only when no published portal
  depends on it. Adding a region requires rebuilding both portals.

## First administrator

Production has no seeded accounts. Create the first administrator with the
Admin API's password hashing, then grant management while connected as the
migration owner:

```sql
INSERT INTO vetchium.admin_permissions (admin_user_id, permission)
SELECT admin_user_id, 'admin:manage_users'
FROM vetchium.admin_users
WHERE email_address = 'chosen-admin@example.com'
ON CONFLICT (admin_user_id, permission) DO NOTHING;
```

`admin:manage_users` implies `admin:view_users`. Use the same statement to
recover a region that lost its last manager.

## Operations

```bash
docker stack services sgp
docker service logs -f sgp_hub-api     # likewise admin-api, orgs-api, mesh-api, mcp-server, workers
docker service ps sgp_admin-api
```

Logs are structured JSON. `event=request_error`, `event=worker_job_error`, and
`event=process_exit` mark failures; expected 4xx is logged at warning.

- Application services roll start-first; workers, PostgreSQL, and SeaweedFS
  roll stop-first.
- Never scale `workers` beyond one replica; there is no task locking.
- PostgreSQL and SeaweedFS are single instances on node-local storage: set up
  tested, encrypted, off-host backups before production use, in the region's
  country.
- A PostgreSQL major-version change needs a dump and restore, or
  `pg_upgrade`: the new image refuses an older data directory.
- MCP has no public route. Publishing it needs OAuth, TLS, and request limits
  first, then a router in `traefik.json` to `http://mcp-server:8080`.

## SeaweedFS backup and restore

- Back up the `seaweed-data` volume together with the region's PostgreSQL
  volume and the three S3 secrets, after quiescing profile writes and object
  deletion.
- Restore all of them from the same recovery point with writes and workers
  stopped. Start `seaweedfs`, check that referenced objects read with signed
  requests and anonymous requests are denied, then resume.
- Never pair an empty object volume with old database references. A
  database-only or object-only restore needs reconciliation of missing and
  orphaned objects before reopening the region.

