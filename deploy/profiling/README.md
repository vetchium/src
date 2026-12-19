# Profiling

Profiling measures how much load one set of hosts carries. Three hosts run the
platform: a global host and one host each for the `sgp` and `deu` regions. This
machine, the control host, deploys to them, seeds accounts, generates load,
and shows the results. The specification is
[`agent-guides/profiling.md`](../../agent-guides/profiling.md).

Profiling data is disposable. Every `make profiling` run starts over.

## What runs where

| Host | Runs |
| --- | --- |
| global | `global-coordinator`, `global-db`, node exporter, cAdvisor, PostgreSQL exporter |
| `sgp`, `deu` | Traefik, `db`, SeaweedFS, `admin-api`, `admin-ui`, `hub-api`, `orgs-api`, `mesh-api`, `workers`, `smtp-sink`, and the three exporters |
| control host | VictoriaMetrics (`127.0.0.1:28428`), Grafana (`127.0.0.1:28090`), and k6 |

The Hub and Orgs portals do not run. k6 calls the APIs.

## Prerequisites

Control host: Linux or macOS with Docker, Docker Compose v2, `ssh`, `tar`,
`openssl`, `make`, and Go (the seeder runs here).

Each of the three hosts:

- Docker Engine and Docker Compose v2. The target installs nothing.
- Key-based SSH for `PROFILING_SSH_USER` (default `$USER`), which runs Docker
  without `sudo`.
- Reachable ports between the machines:

| From | To | Port | Use |
| --- | --- | --- | --- |
| control host | each host | 22 | SSH and file copy |
| control host | `sgp`, `deu` | 80 | Hub and Orgs APIs for k6 |
| control host | `sgp`, `deu` | 8081, 8082 | Admin portal, signed media |
| control host | each host | 9100, 9187, 9200 | exporters |
| control host | `sgp`, `deu` | 9464 to 9470 | service metrics |
| control host | global | 9464 | coordinator metrics |
| `sgp`, `deu` | global | 8080 | coordinator |
| `sgp`, `deu` | each other | 8443 | mesh |

The targets never change a host firewall. Open these ports yourself. PostgreSQL
binds `127.0.0.1:5432` on each host and `make profiling-seed` reaches it over
SSH.

The exporters (9100, 9187, and 9200, the privileged cAdvisor) and the service
metrics ports (9464 to 9470) publish without authentication. Allow 9100, 9187,
9200, and 9464 to 9470 only from the control host.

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
```

| Variable | Default | Meaning |
| --- | --- | --- |
| `TAG` | `latest` | image tag to pull |
| `REGISTRY` | `ghcr.io/vetchium` | image registry |
| `PROFILING_SSH_USER` | `$USER` | SSH user on the hosts |
| `PROFILING_REMOTE_DIR` | `vetchium-profiling` | directory under the SSH user's home |
| `PROFILING_HOST_MEMORY_KB`, `PROFILING_HOST_CPUS` | read over SSH | set both to skip the SSH read |

The target checks Docker on each host, generates secrets and keys, copies each
host's files, runs migrations, creates `admin@<region>.test` in each region,
starts the services, and starts the monitoring project here. It replaces
everything of the previous run.

PostgreSQL settings come from each host's memory and CPU count. No service has
a CPU or memory limit.

`make profiling-info` prints every URL and where the credentials are. Run it
with no addresses after a deploy.

## Seed

```bash
make profiling-seed GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip> \
  [HUB_USERS=1000] [ORGS=20] [ORG_USERS=5]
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
| `RATE` | 50 | load scenarios | iterations per second at the hold |
| `DURATION` | `10m` | load scenarios | run length; the rate ramps over the first 20% |
| `VUS` | 20 | `seed-content` | parallel virtual users |
| `OPENINGS_PER_ORG` | 10 | `seed-content` | published Openings for each Org |
| `POSTS_PER_USER` | 3 | `seed-content` | posts for each Hub user |
| `FOLLOWS_PER_USER` | 10 | `seed-content` | follows for each Hub user |
| `APPLICATIONS_PER_USER` | 2 | `seed-content` | applications for each Hub user |

30% of the follows, applications, and Opening reads go to the other
region. A run reports a failure when more than 1% of requests fail or the
`http_req_duration` p99 exceeds 1000 ms. The run continues either way.

Each Hub user may create 100 posts (PST-POS-003) and 200 follows (PST-FOL-004)
in a rolling 24 hours, and the API answers 429 beyond that, which would cap a
rate search. Before it starts, `profiling-load` estimates the posts and follows
per Hub user as `RATE` x duration in seconds x the scenario's share / the number
of Hub users in `.state/accounts.json` (both regions), and prints a warning when
posts exceed 100 or follows exceed 200. The shares are posts 10% and follows 5%
for `timeline`, posts 6% and follows 3% for `mixed`, and none for `openings` and
`pipeline`. Seed more Hub users or lower `RATE` or `DURATION` when it warns.

k6 runs in a pinned image. Its web dashboard report lands in
`deploy/profiling/.state/reports/<scenario>-<UTC time>.html`.

## Read the results

Open Grafana at `http://127.0.0.1:28090`. The dashboards:

| Dashboard | Shows |
| --- | --- |
| Profiling: k6 | virtual users, iterations, request rate, failures, latency p50, p95, and p99 by operation, by region, and by `cross_region`, checks, `pipeline_empty` |
| Profiling: hosts and containers | CPU, load, memory, disk, and network of each host; CPU and memory of each container |
| Profiling: PostgreSQL | connections, transactions, cache hit ratio, row counts, deadlocks, database size, and the 20 slowest statements |
| Vetchium | the development dashboard: request rate, errors, and latency of each service |

Pick the `tenant` variable to compare `sgp`, `deu`, and `global`.

The `pipeline_empty` counter counts pipeline iterations that found nothing to
move. A run where it dominates measures reads only.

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
make profiling-clean GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>
```

This removes the projects, volumes, and copied files on the three hosts and the
monitoring project here. `.secrets/` and `.state/` stay until the next deploy.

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
