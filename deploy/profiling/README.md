# Profiling

Profiling measures which sizings of accounts, content, and traffic one set of
hosts carries. Three hosts run the platform: a global host and one host each for
the `sgp` and `deu` regions. This machine, the control host, deploys to them,
seeds accounts, generates load, and decides for each sizing whether the hosts
carried it. `make profiling` does all of it. The specification is
[`agent-guides/profiling.md`](../../agent-guides/profiling.md).

The hosts can be anywhere the control host reaches over SSH: virtual machines
you made, or servers at a cloud provider. Optional load hosts run k6
near the hosts, so the control host's own network does not limit the load.

Each `make profiling` run deploys from scratch. The metrics (for 30 days) and
the reports of earlier runs stay on the control host, so you can compare
providers. The only commands are `make profiling` and `make profiling-clean`.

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
  installs nothing. Docker 29 with its containerd image store works.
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

Each load host needs Docker, the same SSH access, and a clock within 30
seconds of the control host's. Nothing else.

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
- PostgreSQL binds `127.0.0.1:5432` on each host. The seeder
  reaches it over SSH.
- The Admin portal (8081) needs no open port: reach it through an SSH tunnel
  (see Run).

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

## Run

```bash
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip> VMSIZING=m
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip> VMSIZING=xs,s,m
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip> LOAD_HOSTS='<ip1> <ip2>'
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip> \
  PROFILING_SSH_USER=ubuntu PROFILING_SSH_OPTS='-i ~/.ssh/cloud' \
  PROFILING_RUN=provider-a-4cpu
```

| Variable | Default | Meaning |
| --- | --- | --- |
| `VMSIZING` | the first sizing of the file | sizings to run, one name or a comma list; they run in the file's order, whatever the order you give |
| `VMSIZING_FILE` | `deploy/profiling/vmsizing.json` | sizings file; a relative path starts at the repository root |
| `LOAD_HOSTS` | empty | space-separated machines that run k6; empty runs k6 here |
| `TAG` | `latest` | image tag to pull |
| `REGISTRY` | `ghcr.io/vetchium` | image registry |
| `PROFILING_SSH_USER` | `$USER` | SSH user on the hosts and load hosts |
| `PROFILING_SSH_OPTS` | empty | extra `ssh` options for every host, such as `-i <key>` or `-p <port>`; no quotes, `$`, `\`, `` ` ``, `%`, or `#`; put per-host differences and options such as `ProxyCommand` in `~/.ssh/config` |
| `PROFILING_REMOTE_DIR` | `vetchium-profiling` | one directory name, without a slash, under the SSH user's home |
| `PROFILING_RUN` | UTC time of the deploy | run name; labels every metric and names the reports folder; must be new |
| `PROFILING_HOST_MEMORY_KB`, `PROFILING_HOST_CPUS` | read over SSH | set both to skip the SSH read |

`make profiling` first checks the sizings file, `VMSIZING`, and the Org seats,
and stops with a message before it touches a host when one is wrong. It then
deploys from scratch once and runs the selected sizings on that deploy:

1. Checks SSH and Docker on each host.
2. Generates secrets and keys.
3. Removes the previous profiling project from each host.
4. Copies each host's files, runs migrations, and creates
   `admin@<region>.test` in each region.
5. Starts the services, then starts or updates the monitoring project here. Its
   earlier metrics stay.
6. Runs each selected sizing, smallest first (see below).
7. Prints the report header, the report path, and the URLs and credential
   locations that `info` prints.

PostgreSQL settings come from each host's memory and CPU count. No service has
a CPU or memory limit. The connection pools are fixed by the config
(`database.maxConnections`), 60 for one tenant, so the `max_connections` floor
of 200 holds on the smallest host.

The environment stays up when the run ends, so you can open Grafana and the
Admin portal. The Admin portal needs a secure context in the browser, so open it
through the SSH tunnel that the run prints, for example:

```bash
ssh -N -L 18081:127.0.0.1:8081 <user>@<sgp-ip>
```

Then open `http://127.0.0.1:18081`. Port 18082 is for `deu`.

## The sizings file

`deploy/profiling/vmsizing.json` holds the pass `criteria` and the `sizings`,
smallest first. Counts are for each region, except `rate`, which is the total
for both.

| Sizing | Hub users | Orgs | `rate` (iterations per second) | `seedVUs` |
| --- | --- | --- | --- | --- |
| `xs` | 500 | 10 | 25 | 10 |
| `s` | 2,000 | 40 | 100 | 20 |
| `m` | 8,000 | 160 | 400 | 40 |
| `l` | 32,000 | 640 | 1,600 | 80 |
| `xl` | 128,000 | 2,560 | 6,400 | 160 |

Every sizing has 5 users for each Org, 10 Openings for each Org, 3 posts, 10
follows, and 2 applications for each Hub user, a 2 minute `warmup`, and a 10
minute `hold`.

| Criterion | Default | Meaning |
| --- | --- | --- |
| `maxServerErrorRatio` | 0.001 | share of requests that Traefik answers with 5xx |
| `maxUnexpectedResponseRatio` | 0.001 | share of k6 requests answered with a status the call does not accept |
| `maxConnectionErrorRatio` | 0.001 | share of k6 requests that get no answer |
| `maxP99Milliseconds` | 1000 | p99 latency at the gateway (Traefik) |
| `maxDroppedIterationRatio` | 0.01 | share of iterations k6 could not start |
| `maxLoadHostCpuRatio` | 0.85 | average CPU of a load host during the hold |

To change the sizings, edit the file, or copy it and pass `VMSIZING_FILE=<path>`.
The run copies the file to `reports/<run>/vmsizing.json` and reads only the
copy, so an edit during the run changes nothing. The runner rejects a file
where:

- a name repeats or has characters other than `a-z`, `0-9`, and `-`;
- a count is not a positive integer;
- a duration is not a positive whole number with `ms`, `s`, `m`, or `h`, such
  as `90s` or `10m`, or a `hold` is shorter than `1m`;
- `orgUsers` differs between sizings, or no Org plan that the regions offer
  has that many seats;
- `hubUsers`, `orgs`, or `rate` does not grow from one sizing to the next,
  because each sizing's data holds the previous one's;
- the posts for one Hub user in a run exceed 100 in 24 hours (PST-POS-003), or
  the follows exceed 200 (PST-FOL-004). The count adds the seeded posts and
  the posts of the run: `rate` x (`warmup` + `hold`) in seconds x 0.06,
  divided by the Hub users of both regions. Follows use 0.03.

## What each sizing does

For each selected sizing, smallest first:

1. Records each container's status and restart count on the three hosts.
2. Seeds accounts up to the sizing's totals. The seeder adds only the accounts
   the databases lack, so a sizing starts from the previous one's data. It
   rewrites `.state/accounts.json`, which holds the users' shared password and
   a session token for every account.
3. Creates content for the new accounts only, in three k6 runs: `seed-orgs`
   (Orgs create and publish Openings), `seed-hub` (Hub users follow, post,
   reply, and apply), and `seed-pipeline` (Org users move candidacies,
   schedule interviews, and make offers). Each run spreads its accounts over
   `seedVUs` virtual users. A failed check, or a run that ends before it
   handles every account, makes the sizing fail with "failed while creating
   content".
4. Runs `mixed`: the traffic ramps from 0 to `rate` over `warmup`, then holds
   for `hold`. Of `rate`, 60% runs the Timeline workload, 30% the Openings
   workload, and 10% the hiring pipeline. 30% of follows, applications, and
   Opening reads go to the other region. It samples each load host's CPU.
5. Waits for the last scrape and records the containers again.
6. Evaluates the hold, writes the sizing's section of the report, and prints
   one line with the verdict.

The run stops after the first sizing that is not a `pass`. The `make` command
still succeeds then, because a verdict is a result. It fails only when the tools
fail:

- a bad file, or an SSH or deploy failure;
- k6 crashed, was killed, or lost its SSH session;
- a series the verdict needs is missing, or k6 sent fewer iterations than the
  rate schedules. The message names each missing series. Missing worker
  series mean the images predate the workers metrics: deploy a `TAG` built
  from this checkout or a later one.

### Verdicts

| Verdict | Means |
| --- | --- |
| `pass` | every criterion held during the hold |
| `fail` | the hosts did not carry the sizing; the report lists each reason (see below) |
| `inconclusive` | a load host's CPU averaged above the limit, so the load generators distorted the result. Add machines to `LOAD_HOSTS` and run again. |

A sizing fails for any of these reasons:

- Traefik 5xx answers, unexpected answers, or the gateway p99 latency are above
  the limit.
- A container restarted, was killed for memory, or is not running.
- The kernel killed a process for memory.
- A worker job failed, ran longer than its interval, or completed no run in
  the hold.
- The connection error ratio is above its limit.
- k6 dropped iterations above the limit: the servers answered too slowly for
  k6 to keep the rate.
- The content failed.

## Contention run

```bash
make -C deploy/profiling contention GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>
```

After the last sizing of a deploy, this runs the requests that could wait for
each other (`docs/query-locking.md` section 5), the sign-in lookup, and Opening
search, for 5 minutes. `HOLD` changes the time and `CONTENTION_REGION` the
region. It runs once on a deploy: it ends the sessions of 20 Hub users and
accepts the seeded invitations. It gives no verdict; read the k6 report.

## Load hosts

Without `LOAD_HOSTS`, every latency includes the network path from the control
host to the hosts, and the control host's CPU and bandwidth cap the rate. To
compare providers, put one or more load hosts in the same region as the hosts.

With `LOAD_HOSTS`:

- Each load host runs one k6 execution segment, so it gets an equal share of
  `rate` and of the virtual users.
- The run first checks SSH, the clock, the reverse SSH forward, and Docker on
  every load host. The SSH server must allow TCP forwarding. Name each host
  once.
- The run copies the scenarios and `accounts.json` to each load host. When k6
  ends, fails, or stops on Ctrl-C, the run stops it there and deletes the copy,
  because `accounts.json` holds session tokens.
- Each load host sends its metrics through a reverse SSH tunnel to
  VictoriaMetrics here. The control host opens no port, also behind NAT.
- Each load host writes its own report and log, named
  `<scenario>-<sizing>-<UTC time>-<host>.html` and `.log`.
- The content runs use the first load host only, because each run checks
  that one k6 handled every account.

The hold's start and end come from the clock of a load host, the CPU samples
from the control host's, and the metrics from the clocks of the hosts. Keep
every clock within a few seconds; the run refuses a load host 30 seconds off.

## Read the results

`deploy/profiling/reports/<run>/report.md` has the header and one section for
each sizing run. The header holds the image tag, each host's CPUs and memory,
the load hosts, and the highest sizing carried. A section holds the verdict and
its reasons, every criterion with its measured value and limit, the seeding
times, the k6 virtual users, the worker jobs, and the headroom during the hold.
The headroom covers:

- CPU, memory, disk busy time, and free space on the Docker filesystem;
- PostgreSQL connections against `max_connections`;
- network, and Traefik open connections;
- the busiest containers of each host;
- response bytes for each request, with the 30-day egress;
- the resource closest to its limit.

`report.json` holds the same figures.

For more detail, open Grafana at `http://127.0.0.1:28090`. Each sizing section
links the dashboards to the hold's time range. The dashboards:

| Dashboard | Shows |
| --- | --- |
| Profiling: k6 | virtual users, iterations, request rate, failures, latency p50, p95, and p99 by operation, by region, and by `cross_region`, checks, `pipeline_empty` |
| Profiling: hosts and containers | CPU, load, memory, disk, and network of each host; CPU and memory of each container |
| Profiling: PostgreSQL | connections, transactions, cache hit ratio, row counts, deadlocks, database size, and the 20 slowest statements |
| Profiling: gateway and workers | Traefik open connections, 502, 503, and 504 answers, request and response bytes, latency by entrypoint, worker job run time against its interval |
| Vetchium | the development dashboard: request rate, errors, and latency of each service |

Pick the `tenant` variable to compare `sgp`, `deu`, and `global`. Every series
carries a `run` label, k6 series also carry `sizing` and `load_host`. With
several load hosts, the k6 panels add the counts and rates, and show the highest
percentile of any load host.

`deploy/profiling/reports/<run>/` keeps, for each run:

| File | Holds |
| --- | --- |
| `report.md`, `report.json` | the verdicts and measurements of every sizing |
| `vmsizing.json` | the copy of the sizings file that the run read |
| `run.env` | run name, start time, registry, tag, and host addresses |
| `images-<host>.txt` | the tag and digest of every image each host pulled |
| `<scenario>-<sizing>-<time>[-<host>].html` | the k6 web dashboard report |
| `<scenario>-<sizing>-<time>[-<host>].log` | the k6 output |

## From rate to users

A sustained rate gives a user count once you choose how often a user acts:

```
active users = iterations per second x seconds between one user's actions
```

Example: 100 iterations per second with one action a minute from each user
(60 seconds) is 6,000 users online at once. The highest sizing that passes
gives the rate the hosts carry.

## Clean up

```bash
make profiling-clean GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>
```

This removes the profiling project, its volumes, and the copied files on the
three hosts, and the monitoring project and its metrics here. With
`LOAD_HOSTS`, it also removes a k6 container and copied files left on the load
hosts. The reports, `.secrets/`, and `.state/` stay. The addresses default to
those of the last deploy.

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
