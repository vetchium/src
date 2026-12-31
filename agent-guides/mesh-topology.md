# Mesh Topology

Applies to mesh and global-coordinator deployment: certificates and rotation,
listener binding, DNS, firewalls, and the development/CI Compose networks.
Trust and protocol rules are in [`federation.md`](federation.md).

## Certificates and keys

- Keep private keys in mounted secrets. Support overlapping rotation: accept a CA
  bundle and version Docker secret names, so operators can deploy an old-plus-new
  trust bundle, roll each leaf certificate, then remove the old CA, without
  distributing mesh keys to browser-facing processes.
- Each tenant mesh API has separate client and server key pairs. The server
  certificate covers `<tenant-id>.mesh.vetchium.com`; the coordinator's covers
  `global-coordinator.mesh.vetchium.com`.
- The coordinator's container healthcheck uses its own client-auth certificate
  (see `federation.md` for what it may reach).

## Production

- Mutual TLS is the only transport protection between hosts. There is no VPN.
- Each region publishes only the peer listener (`MESH_API_PORT`, default
  `8443`) in host mode. The coordinator host publishes only
  `GLOBAL_COORDINATOR_PORT`, default `8080`.
- The host firewall accepts a mesh port only from the other region hosts and
  the coordinator host. Keep every host's address static; adding a region
  updates every host's allowlist.
- Public DNS resolves `<region>.mesh.vetchium.com` and
  `global-coordinator.mesh.vetchium.com` to their hosts.
- The relay on `8080` is never published; its callers share the host.

## Development, CI, and staging Compose

- Each `mesh-api` joins its tenant's backend network and the shared `mesh`
  network, with the alias `<tenant>.mesh.vetchium.com` on `mesh`. The
  coordinator joins `mesh` with the alias
  `global-coordinator.mesh.vetchium.com`. Peers verify the same server names as
  in production.
- The relay's callers are the tenant's own API servers and workers on the backend
  network.
- CI publishes each tenant's relay and peer listener on `127.0.0.1` only, for
  `playwright/lib/mesh.ts`, through the non-internal `mesh_test_access`
  network. Development publishes neither.
- CI `ind1` points its coordinator URL at an unreachable address
  (`config/ci/ind1.json`) to exercise fail-closed and pending paths. Never give
  an `ind1` fixture anything that needs a global claim.
- `ind1` cannot load `country_shards` from the coordinator, so CI's one-shot
  `country-shards-copy-ind1` copies the table into its database. Besides
  `victoriametrics`, it is the only container on both `global_backend` and a
  tenant network.
- Each isolated network gets a distinct `/24` within `10.231.0.0/16`. The
  four-tenant topology exceeds Docker's default address-pool capacity on some
  hosts; do not merge tenant networks to work around it. If the range overlaps a
  host VPN or LAN, set `VETCHIUM_DOCKER_NETWORK_OCTET` to a free second octet for
  the whole Compose project before startup.
- Staging (`deploy/staging/`) runs one Compose project per region with the
  same aliases over the shared `vetchium-staging-mesh` network. Its networks
  take `10.232.0.0/16` (`VETCHIUM_STAGING_NETWORK_OCTET`) so it runs beside the
  development or CI stack.
