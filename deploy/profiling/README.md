# Profiling

Profiling measures how much load one set of hosts carries. Three hosts run the
platform: a global host and one host each for the `sgp` and `deu` regions. This
machine, the control host, deploys to them, seeds accounts, generates load,
and shows the results. The specification is
[`agent-guides/profiling.md`](../../agent-guides/profiling.md).

The hosts can be anywhere the control host reaches over SSH: virtual machines
on this machine, or servers at a cloud provider. Optional load hosts run k6
near the hosts, so the control host's own network does not limit the load.

Each `make profiling` run deploys from scratch. The metrics (for 30 days) and
the reports of earlier runs stay on the control host, so you can compare
providers.

## What runs where

| Host | Runs |
| --- | --- |
| global | `global-coordinator`, `global-db`, node exporter, cAdvisor, PostgreSQL exporter |
| `sgp`, `deu` | Traefik, `db`, SeaweedFS, `admin-api`, `admin-ui`, `hub-api`, `orgs-api`, `mesh-api`, `workers`, `smtp-sink`, and the three exporters |
| control host | VictoriaMetrics (`127.0.0.1:28428`), Grafana (`127.0.0.1:28090`), and k6 when `LOAD_HOSTS` is empty |
| load hosts (optional) | k6, one share of the load each |

The Hub and Orgs portals do not run. k6 calls the APIs.

## Prerequisites

Control host: Linux or macOS with Docker, Docker Compose v2, `ssh`, `tar`,
`openssl`, `make`, and Go (the seeder runs here).

Each of the three hosts:

- Docker Engine and Docker Compose v2 from Docker's apt repository
  ([install guide](https://docs.docker.com/engine/install/)). The target
  installs nothing.
- Not the Ubuntu snap Docker: its containers with `no-new-privileges` cannot
  start, and its data root is not `/var/lib/docker`. `make profiling` checks
  both before it changes a host.
- Key-based SSH for `PROFILING_SSH_USER` (default `$USER`), which runs Docker
  without `sudo`. Accept each host key once, for example with
  `ssh <user>@<ip> true`, because the targets run SSH in batch mode.
- An IPv4 address that the control host and the other two hosts reach.
- A clock within 30 seconds of the control host's. A run's certificates start
  when `make profiling` makes them, so a host that is behind refuses them. A
  virtual machine's clock stops while its host sleeps; with chrony, add
  `makestep 1 -1` so it steps the clock back on any offset.
  `make profiling` checks the offset before it changes a host.

Each load host needs Docker and the same SSH access. Nothing else.

### Hosts as Lima VMs on macOS

On a macOS control host with [Lima](https://lima-vm.io) (`brew install
lima`), one target makes the three hosts. The VMs use Lima's shared network,
which needs `socket_vmnet` in a root-owned path and Lima's sudoers file. Set
both up once:

```bash
brew install socket_vmnet
```

```bash
sudo install -d -o root -g wheel -m 755 /opt/socket_vmnet/bin
```

```bash
sudo install -o root -g wheel -m 755 "$(brew --prefix)/opt/socket_vmnet/bin/socket_vmnet" /opt/socket_vmnet/bin/socket_vmnet
```

```bash
limactl sudoers > /tmp/etc_sudoers.d_lima && sudo install -o root -g wheel -m 444 /tmp/etc_sudoers.d_lima /private/etc/sudoers.d/lima
```

Then:

```bash
make profiling-lima
```

It creates or starts `vetchium-profiling-global`, `vetchium-profiling-sgp`,
and `vetchium-profiling-deu` from `deploy/profiling/lima/host.yaml`, with
Docker Engine, chrony set to `makestep 1 -1`, and your `~/.ssh/*.pub` keys.
Each VM gets an address on Lima's shared network, which the other VMs reach,
and forwards no ports to this
machine. The target records each VM's SSH host key and prints the
`make profiling` command with the three addresses.

`PROFILING_VM_CPUS` (default 4), `PROFILING_VM_MEMORY_GIB` (8), and
`PROFILING_VM_DISK_GIB` (50) size a VM when it is created. To change the size
of existing VMs, delete them first. `make profiling-lima-delete` deletes the
three VMs and everything on them.

No other target uses Lima, so a Linux control host needs none.

### Ports

| From | To | Port | Use |
| --- | --- | --- | --- |
| control host | each host and load host | 22 | SSH and file copy |
| control host, or each load host | `sgp`, `deu` | 80 | Hub and Orgs APIs for k6 |
| browsers that show Admin portal pictures | `sgp`, `deu` | 8082 | signed media |
| control host | each host | 9100, 9187, 9200 | exporters |
| control host | `sgp`, `deu` | 9464 to 9470 | service metrics |
| control host | global | 9464 | coordinator metrics |
| `sgp`, `deu` | global | 8080 | coordinator |
| `sgp`, `deu` | each other | 8443 | mesh |

The targets never change a firewall. Open these ports yourself, and keep every
other port closed:

- The exporters (9100, 9187, and 9200, the privileged cAdvisor) and the service
  metrics ports (9464 to 9470) publish without authentication. Allow them only
  from the control host's address.
- Port 80 carries the seeded session tokens in plain text. Allow it only from
  the control host or the load hosts.
- Docker publishes ports through its own iptables rules, so `ufw` and
  `firewalld` rules on the host do not block them. Use the provider's network
  firewall or security group, or rules in the `DOCKER-USER` chain.
- PostgreSQL binds `127.0.0.1:5432` on each host. `make profiling-seed`
  reaches it over SSH.
- The Admin portal (8081) needs no open port: reach it through an SSH tunnel
  (see Deploy).

## Images

The hosts pull `ghcr.io/vetchium/<name>:<tag>` without logging in, so each
package must be public: in GitHub, open the package, then Package settings,
then Change visibility. The packages are `admin-api`, `admin-ui`, `hub-api`,
`orgs-api`, `mesh-api`, `workers`, `smtp-sink`, `migrate`, `global-migrate`,
and `global-coordinator`.

Push the images from a clean checkout:

```bash
make publish                # tags the commit and moves latest
make publish TAG=v1.2.3     # tags v1.2.3 and moves latest
```

## Deploy

```bash
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip> \
  PROFILING_SSH_USER=ubuntu PROFILING_SSH_OPTS='-i ~/.ssh/cloud' \
  PROFILING_RUN=provider-a-4cpu
```

| Variable | Default | Meaning |
| --- | --- | --- |
| `TAG` | `latest` | image tag to pull |
| `REGISTRY` | `ghcr.io/vetchium` | image registry |
| `PROFILING_SSH_USER` | `$USER` | SSH user on the hosts and load hosts |
| `PROFILING_SSH_OPTS` | empty | extra `ssh` options for every host, such as `-i <key>` or `-p <port>`; no quotes, `$`, `\`, `` ` ``, `%`, or `#`; put per-host differences and options such as `ProxyCommand` in `~/.ssh/config` |
| `PROFILING_REMOTE_DIR` | `vetchium-profiling` | one directory name, without a slash, under the SSH user's home |
| `PROFILING_RUN` | UTC time of the deploy | run name; labels every metric and names the reports folder; must be new |
| `PROFILING_HOST_MEMORY_KB`, `PROFILING_HOST_CPUS` | read over SSH | set both to skip the SSH read |

The target:

1. Checks SSH and Docker on each host.
2. Generates secrets and keys.
3. Removes the previous profiling project from each host.
4. Copies each host's files, runs migrations, and creates
   `admin@<region>.test` in each region.
5. Starts the services.
6. Starts or updates the monitoring project here. Its earlier metrics stay.

It records the addresses, `PROFILING_SSH_USER`, `PROFILING_SSH_OPTS`,
`PROFILING_REMOTE_DIR`, and `PROFILING_RUN` in
`deploy/profiling/.state/hosts.env`. `make profiling-seed`, `make
profiling-load`, `make profiling-info`, and `make profiling-clean` use them
when you do not give them. `make profiling` never reads them, so give the SSH
settings again for each deploy.

PostgreSQL settings come from each host's memory and CPU count. No service has
a CPU or memory limit. The connection pools are fixed by the config
(`database.maxConnections`), 60 for one tenant, so the `max_connections` floor
of 200 holds on the smallest host.

`make profiling-info` prints every URL and where the credentials are. The
Admin portal needs a secure context in the browser, so open it through the
SSH tunnel that `make profiling-info` prints, for example:

```bash
ssh -N -L 18081:127.0.0.1:8081 <user>@<sgp-ip>
```

Then open `http://127.0.0.1:18081`. Port 18082 is for `deu`.

## Seed

```bash
make profiling-seed [HUB_USERS=1000] [ORGS=20] [ORG_USERS=5]
```

The sizes apply to each region. The seeder writes accounts and 365-day sessions
straight into the databases and sends no mail. It writes
`deploy/profiling/.state/accounts.json` (mode 0600), which k6 reads. It refuses
a database it has seeded, so seed once for each deploy.

All seeded users share the password in
`deploy/profiling/.secrets/profiling_user_password`.

## Load

Seed content first, then run a scenario:

```bash
make profiling-load SCENARIO=seed-content
make profiling-load SCENARIO=timeline RATE=50 DURATION=10m
make profiling-load SCENARIO=timeline RATE=400 LOAD_HOSTS='<ip1> <ip2>'
```

| Scenario | Does |
| --- | --- |
| `seed-content` | Orgs create and publish Openings; Hub users follow, post, reply, and apply; Org users move candidacies, schedule interviews, and make offers. Run it once for each dataset. |
| `timeline` | 80% Timeline reads, 10% posts, 5% replies, 5% follows |
| `openings` | 60% Opening lists and searches, 30% Opening views, 10% applications |
| `pipeline` | Org users list applications, view a candidacy, and move it through stage, interview, and offer |
| `mixed` | `timeline`, `openings`, and `pipeline` at 60%, 30%, and 10% of `RATE` |

| Variable | Default | Applies to | Meaning |
| --- | --- | --- | --- |
| `RATE` | 50 | load scenarios | iterations per second at the hold, across all load hosts |
| `DURATION` | `10m` | load scenarios | run length; the rate ramps over the first 20% |
| `LOAD_HOSTS` | empty | all | space-separated machines that run k6; empty runs k6 here |
| `VUS` | 20 | `seed-content` | parallel virtual users |
| `OPENINGS_PER_ORG` | 10 | `seed-content` | published Openings for each Org |
| `POSTS_PER_USER` | 3 | `seed-content` | posts for each Hub user |
| `FOLLOWS_PER_USER` | 10 | `seed-content` | follows for each Hub user |
| `APPLICATIONS_PER_USER` | 2 | `seed-content` | applications for each Hub user |

30% of the follows, applications, and Opening reads go to the other
region. A load scenario reports a failure when more than 1% of requests fail
or the `http_req_duration` p99 exceeds 1000 ms. The run continues either way,
and `make` exits non-zero at the end.

`seed-content` exits non-zero when any check fails. Each failed request drops
the rest of that user's content, so the dataset is then slightly short. Deploy
and seed again when you need a complete dataset.

Each Hub user may create 100 posts (PST-POS-003) and 200 follows (PST-FOL-004)
in a rolling 24 hours, and the API answers 429 beyond that, which would cap a
rate search. Before it starts, `profiling-load` estimates the posts and follows
per Hub user as `RATE` x duration in seconds x the scenario's share / the number
of Hub users in `.state/accounts.json` (both regions), and prints a warning when
posts exceed 100 or follows exceed 200. The shares are posts 10% and follows 5%
for `timeline`, posts 6% and follows 3% for `mixed`, and none for `openings` and
`pipeline`. Seed more Hub users or lower `RATE` or `DURATION` when it warns.

k6 runs in a pinned image. Its web dashboard report lands in
`deploy/profiling/reports/<run>/<scenario>-<UTC time>.html`.

### Load hosts

Without `LOAD_HOSTS`, every latency includes the network path from the control
host to the hosts, and the control host's bandwidth caps the rate. To compare
providers, put one or more load hosts in the same region as the hosts.

With `LOAD_HOSTS`:

- Each load host runs one k6 execution segment, so it gets an equal share of
  `RATE` and of the virtual users.
- The target first checks SSH, the reverse SSH forward, and Docker on every
  load host. The SSH server must allow TCP forwarding. Name each host once.
- The target copies the scenarios and `accounts.json` to each load host. When
  the run ends, fails, or stops on Ctrl-C, it stops k6 there and deletes the
  copy, because `accounts.json` holds session tokens.
- Each load host sends its metrics through a reverse SSH tunnel to
  VictoriaMetrics here. The control host opens no port, also behind NAT.
- Each load host writes its own report and log, named
  `<scenario>-<UTC time>-<host>.html` and `.log`.
- `seed-content` runs on the first load host only, because its setup and
  teardown phases must run once.

Add load hosts until the hosts, not the load hosts, reach their limit. Read the
load hosts' CPU before you trust a result.

## Read the results

Open Grafana at `http://127.0.0.1:28090`. The dashboards:

| Dashboard | Shows |
| --- | --- |
| Profiling: k6 | virtual users, iterations, request rate, failures, latency p50, p95, and p99 by operation, by region, and by `cross_region`, checks, `pipeline_empty` |
| Profiling: hosts and containers | CPU, load, memory, disk, and network of each host; CPU and memory of each container |
| Profiling: PostgreSQL | connections, transactions, cache hit ratio, row counts, deadlocks, database size, and the 20 slowest statements |
| Vetchium | the development dashboard: request rate, errors, and latency of each service |

Pick the `tenant` variable to compare `sgp`, `deu`, and `global`. Pick the time
range of one run to see it alone. Every series also carries a `run` label, and
k6 series carry `load_host`.

With several load hosts, the k6 panels add the counts and rates, and show the
highest percentile of any load host.

The `pipeline_empty` counter counts pipeline iterations that found nothing to
move. A run where it dominates measures reads only.

`deploy/profiling/reports/<run>/` keeps, for each run:

| File | Holds |
| --- | --- |
| `run.env` | run name, start time, registry, tag, and host addresses |
| `images-<host>.txt` | the tag and digest of every image each host pulled |
| `<scenario>-<time>[-<host>].html` | the k6 web dashboard report |
| `<scenario>-<time>-<host>.log` | the k6 output of one load host |

## From rate to users

A sustained rate gives a user count once you choose how often a user acts:

```
active users = iterations per second x seconds between one user's actions
```

Example: 50 iterations per second with one action a minute from each user
(60 seconds) is 3000 users online at once. Raise `RATE` in steps, and hold each
step for `DURATION`. The last step at which failures stay below 1% and p99 stays
below 1000 ms is the sustained rate. Read the host dashboard at that step to see
which resource limits it.

## Clean up

```bash
make profiling-clean
```

This removes the profiling project, its volumes, and the copied files on the
three hosts, and the monitoring project and its metrics here. With
`LOAD_HOSTS`, it also removes a k6 container and copied files left on the load
hosts. The reports, `.secrets/`, and `.state/` stay.

## What differs from production

| Area | Profiling |
| --- | --- |
| Transport | plain HTTP by IP, no TLS, no DNS, no Cloudflare |
| Mail | `smtp-sink` accepts and drops every message |
| PostgreSQL | tuned to the host; `pg_stat_statements` on |
| Resource limits | none |
| Org domains | special-use domains such as `.test` are trusted |
| Accounts | seeded straight into the databases, not signed up |
| Portals, AI models | not deployed |
| Hosts | one host for each region and one for the global services |
