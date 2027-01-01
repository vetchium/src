# Vetchium வெட்சியம்

![Vetchium V composed of multicolor Ixora flowers](V.png)

**Vetchium** draws its name from **வெட்சி** (_Vetchi_) in Tamil tradition:

- [**The Vetchi flower**](https://ta.wikipedia.org/wiki/%E0%AE%B5%E0%AF%86%E0%AE%9F%E0%AF%8D%E0%AE%9A%E0%AE%BF), identified with [Ixora](https://en.wikipedia.org/wiki/Ixora), a flowering shrub native to Southern India.
- [**வெட்சித் திணை** (_Vetchi thinai_)](https://ta.wikipedia.org/wiki/%E0%AE%B5%E0%AF%86%E0%AE%9F%E0%AF%8D%E0%AE%9A%E0%AE%BF%E0%AE%A4%E0%AF%8D_%E0%AE%A4%E0%AE%BF%E0%AE%A3%E0%AF%88), **`ஆநிரை கவர்தல் வெட்சி`** a theme in classical Tamil _puram_ poetry in which warriors seize Cattle (Wealth) from a rival land.

A professional networking and jobs platform. Each region (`sgp`, `usa1`, `deu`,
`ind1`) runs an isolated stack: database, object store, APIs, workers, and the
Admin portal. The Hub and Orgs portals are one static site each, shared by all
regions. Sign-in finds the region from the Hub email address or the Org
domain.

## Requirements

Docker with Compose, GNU Make, Go 1.27.5, Node.js 22.13 or newer. Optional:
[Tilt](https://tilt.dev).

To only run the stack or the tests, Docker with Compose and GNU Make are
enough: use `make docker-dev`, `make docker-seed`, and `make docker-test`.

## Run locally

```bash
make dev        # clean, then start the full stack with all four regions
make dev-seed   # clean, start the stack, then seed Hub users, Orgs, posts, and marketplace
make clean      # stop everything and delete volumes and dev secrets
```

`make docker-dev` and `make docker-seed` do the same as `make dev` and
`make dev-seed`, but run Go and OpenSSL in the `dev-runner` image of
`backend/Dockerfile` instead of on the host. They skip `make sqlc`, so editors
do not get the generated database code. The seed container mounts the Docker
socket to read the seeded accounts back; set `DOCKER_SOCKET` if your engine
serves it elsewhere than `/var/run/docker.sock`. Add `DEV_TOOLS=docker` to
run a single seed target, such as `make dev-accounts DEV_TOOLS=docker`.

Generated database code (`backend/internal/db/sqlc/` and
`backend/internal/globaldb/sqlc/`) is not committed. `make dev`, `make backend`,
`tilt up`, and the test targets generate it; run `make sqlc` after changing SQL
queries or migrations so your editor sees the new code.

The first `make dev` needs the network for images, Go modules, and npm
packages; later runs build offline until a dependency changes.

`make dev-seed` runs `make dev` itself, so it starts from a clean stack and can
be run at any time; do not run `make dev` first. It prints each seeded Hub
user's handle, email, region, and plan.

| What | URL |
| --- | --- |
| Hub portal | http://vetchium.localhost |
| Orgs portal | http://orgs.vetchium.localhost |
| Admin portal | http://admin-ui.`<region>`.localhost |
| Region API | http://`<region>`.api.vetchium.localhost |
| Mailpit (all outgoing mail) | http://127.0.0.1:18025 |
| Grafana (metrics dashboard) | http://127.0.0.1:18090 |
| VictoriaMetrics (metrics store, `vmui`) | http://127.0.0.1:18428/vmui/ |

`EDGE_PORT`, `MAILPIT_PORT`, `GRAFANA_PORT`, and `VICTORIAMETRICS_PORT` change
the published ports.

VictoriaMetrics scrapes every API, worker, the coordinator, and each Traefik
every 10 seconds (`dev/observability/victoriametrics-scrape.yml`). The Grafana
dashboard (`dev/observability/grafana/dashboards/vetchium.json`) shows request
rate, 4xx and 5xx responses, response-time p50, p95, and p99 across all
services, p95 by service and by route, sqlc query latency, the connection pool,
and process CPU and memory. A Go service serves
`/metrics` only when `METRICS_LISTEN_ADDRESS` is set; both compose files set
`:9464`, which no Traefik router reaches. The listener has no TLS, so any
container on the same Docker network, the shared `mesh` included, can read it.

Each region's `config.json` (`config/<region>.json` locally) sets
`marketplace.conversationWindow` (`2160h`, 90 days, everywhere checked in).
Once a chat request is accepted, each side of an agency conversation may
write until the other side's latest activity plus this window, and a
"Not for N days" decline lasts one window.

Tilt runs the same stack with per-service logs and incremental rebuilds:

```bash
tilt up                     # all regions
tilt up -- --tenants sgp    # one region (repeat the flag for more)
tilt up -- --manual         # build once, rebuild on demand
tilt down                   # stop; volumes and secrets survive
```

SeaweedFS requires S3 secrets that grant every bucket. `.dev-secrets` from
before the `hub-article-images` bucket keep it from starting: run `make clean`,
which also deletes the volumes. `make dev` and `make dev-seed` run it first.

Every backend service builds from one Dockerfile, so a backend change rebuilds
all of them; use `--manual` or one region when that is too slow.

## AI models

Drafting Openings with AI calls models through Docker Model Runner on your
machine. Turn it on once and pull the two development models (about 4 GB):

```bash
docker desktop enable model-runner
make dev-ai-models   # ai/qwen3:1.7b and ai/ministral3:3B-Q4_K_M, 16k context
```

The stack's `ai-dev` service relays model calls to Model Runner, which the
internal region networks cannot reach directly. Without Model Runner, a draft
fails with "The AI model did not answer" and uses no credits. Tests never use
Model Runner: the CI stack runs `ai-dev` as a fake model server.

If a draft fails, `docker model logs` shows Model Runner's reason. Rerun
`make dev-ai-models` after restarting Docker Desktop if Ministral answers
"Compute error" (out of GPU memory): it restores the 16k context size.

## Seeded accounts

`make dev-seed` ends by printing every seeded account with its portal link,
read back from each region's database, so the list always matches what was
seeded. `make dev-accounts` prints it again on a running stack. Every account
uses the password `DevPassword123$`.

Each Hub user and Org has a data country, which the printed list shows. A
region's seeded accounts use two of them: `SG` and `MY` in `sgp`, `US` and `MX`
in `usa1`, `DE` and `AT` in `deu`, `IN` and `NP` in `ind1`. Hub users 5 and 7 of each
region's fixture and its second hiring company (`org2`) are in the second one.

`config/country-table.json` (`config/ci/` for the tests) lists each data
country with its location and region. The stack adds the rows to the global
directory with `global-coordinator country-shards apply`, which only adds rows.
`country-shards check` compares the two.

The seeds give each region (`sgp`, `usa1`, `deu`, `ind1`) Admin users with
each combination of access and state, eight Hub users
(`dev/hub-seed-profiles/<region>.json`), three hiring companies
(`org1`–`org3.<region>.test`, one per plan, with Openings and applications in
every state, application questions answered and later revised, and interview
feedback on feedback forms), two staffing agencies (`age1`, a client of every
hiring company in every region with Jobs spread across `agent1@`… owners;
`age2`, for its own region), and one interviewing, assessment, and background-verification
provider each (`itv1`, `asm1`, `bgv1`) with routed work.

Each agency also has chat requests, sent and answered as `agent1@` on
Openings 7 and 3 of `org1.<region>.test`, with Hub users 4 to 7 of
`dev/hub-seed-profiles/<other region>.json`: the next region after the
agency's in `sgp`, `usa1`, `deu`, `ind1` order for `age1`, the one after
that for `age2`. User 4 has the agency's pending request in Hub Messages,
user 5 declined one "Not this Opening", user 6's pending request is on the
agency's Home and its Contacts Requests tab, and the agency declined user
7's for a window. For `age1.sgp.test` they are `david.chen@`,
`ashley.williams@`, `brian.oconnor@`, and `natasha.brooks@usa1.test`.

Seeded Hub users have an ideal job, except users 5 and 7 of each region's
fixture: user 5 hid the Home setup and user 7 still sees it
(`meiling.ong@` and `jiahao.koh@sgp.test`). The published seeded
Openings vary arrangement, remote eligibility, employment type, salary,
experience, and education, so every Opening search filter and the ideal-job
match sort return results in every region.

Silver Hub users also have timeline posts: an open post with one tag, a post
with three tags, and an untagged post. The first Silver user's second post
takes no replies, and the same user closes the third to replies after one
reply. The seed adds replies in the same region and
across two regions, an answer to a sub-reply, a hidden reply, quotes of a post and of a published
Opening, Repeats (same region, of the author's own post, of a quote post, from
the next region, and one undone), one block, and one mute. Free users and Silver authors follow each
other's posts, and two users follow a Silver author of the next region, so
every seeded user's Timeline shows followed posts. The fan-out job delivers
posts written after a follow within a minute.

The workers job `reap-hub-pending-replies` deletes stale pending replies,
and `reap-hub-pending-follows` ends follows pending for 30 days.
`clean-removed-hub-posts` cleans the rows of removed posts. `purge-hub-posts`
deletes every post except an Article more than five years after creation.
`fan-out-hub-posts` sends each new post, quote, and Repeat to its author's
followers' Timelines, and
`trim-hub-timelines` deletes Timeline entries older than 90 days.
`apply-hub-counts` applies the reply, quote, Repeat, and follower count
changes, so a count follows a change within a minute.
`reap-hub-relationships` removes the follow and block rows and copies of idle
pairs after 30 days. Each job has
a timer in the region's `config.json`.

The first Silver user of each region's fixture, such as `priya.ramachandran@`
in `sgp`, also has three Articles: a published one that uses each Markdown
construct and two images, an unpublished one, and a draft. A user of the next
region replies to the published Article, and another quotes it. Open them in
the Hub portal under Posts, then Articles. The workers job
`delete-hub-article-images` deletes images that no Article uses.

Every seeded address ends in `.test`, such as `admin@sgp.test`,
`wei.tan@sgp.test`, and `agent1@age1.sgp.test`. Hub signup accepts addresses at `<region>.test`; `sgp` also accepts
`test1.test` to `test100.test`. Signup and reset emails arrive in Mailpit.

### Org signup domains

Org signup proves domain ownership with a DNS TXT record. In development, CI,
and staging the tenants skip that check for any domain ending in `.test` or `.example`
(`google.test`, `acme.example`): signup completes with no record published.
The seeded Orgs use such names. `example.com`, its subdomains, and every other
domain still get the real lookup against the local `dns-dev` server.
Production never skips it.

## Test

```bash
make test             # every check, the CI stack, and all Playwright tests
make playwright-test  # only Playwright, with the same setup
make docker-test      # make test on a host with only Docker and Make
make fmt              # apply every formatter
```

`make test` leaves the CI stack running for inspection and prints Go coverage
and API contract coverage. The CI stack runs Grafana and VictoriaMetrics too.
It always publishes VictoriaMetrics on 127.0.0.1:18428, where the Playwright
metrics tests read it. Narrower targets per area: `make test-go`,
`make typespec-check`, `make hub-ui-check`, `make orgs-ui-check`,
`make admin-ui-check`, `make portal-ui-check`, `make playwright-check`,
`make sql-check`, `make profiling-k6-check`.

To limit CPU use, set `JOBS`, `GOTESTFLAGS`, and `PLAYWRIGHT_WORKERS`:

```bash
PLAYWRIGHT_WORKERS=2 make test JOBS=2 GOTESTFLAGS='-p 2'
```

`make docker-test` runs `make test` in the image of
`dev/test-runner/Dockerfile` (Go, Node, the Docker CLI, and OpenSSL) on the
host network, with the Docker socket mounted. Its `node_modules`, Go tools,
and Go and npm caches live in `vetchium-test-*` volumes and never replace the
host's. Remove those volumes with `docker volume rm` to free the space. It
passes `JOBS`, `GOTESTFLAGS`, `WAIT_TIMEOUT`, and `PLAYWRIGHT_WORKERS` on to
`make test`.

## Build a feature with a coding agent

Describe the feature to the agent (in Claude Code, `/feature-build <one-line
idea>`). It asks about requirements, confirms the API operations and portal
routes with you, creates a branch, and commits the specification and a task
plan under `.builds/<branch>/`. Then send `resume` in any session, with any
model, to build it task by task; each task is reviewed, committed, and pushed.
`.builds/<branch>/progress.md` shows where the build stands, and the last task
removes the directory. The process is in
[`agent-guides/feature-build.md`](agent-guides/feature-build.md).

## Publish

```bash
make docker                 # build every image
make publish                # push images tagged with this commit, and latest
make publish TAG=v1.2.3     # push images tagged v1.2.3, and latest
make portal-dist            # build the Hub and Orgs static sites into portal-dist/
make staging                # deploy latest to staging on this machine
make staging-clean          # stop staging and delete its data
```

Deployment: [`deploy/production/README.md`](deploy/production/README.md) and
[`deploy/staging/README.md`](deploy/staging/README.md).

## Profiling

Profiling finds which sizings of accounts, content, and traffic three hosts
carry. The hosts are a global host and one host each for `sgp` and `deu`, and
they need only Docker. This machine runs VictoriaMetrics, Grafana, the seeder,
and k6. Set `LOAD_HOSTS` to run k6 on other machines.

```bash
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>                      # the smallest sizing
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip> VMSIZING=m           # the m sizing
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip> VMSIZING=xs,s,m      # xs, then s, then m
make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip> LOAD_HOSTS='<ip1> <ip2>'  # k6 on other machines
make profiling-clean GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>                # remove everything
```

- A sizing is a set of accounts, content, and traffic for each region. The
  sizings are in `deploy/profiling/vmsizing.json`. Each is about four times the
  one before. The file also holds the pass criteria. Edit it, or copy it and
  pass `VMSIZING_FILE=<path>`.
- One deploy runs the selected sizings, smallest first, and stops at the first
  that does not pass. `make profiling` checks the file, `VMSIZING`, and the
  Org seats before it changes a host.
- Each sizing gets the verdict `pass`, `fail`, or `inconclusive`. The report is
  `deploy/profiling/reports/<run>/report.md`.
- A missing metric never passes a sizing: the run stops with a message that
  names it. Deploy a `TAG` built from this checkout or later, because older
  `workers` images lack the job metrics.

The runbook is [`deploy/profiling/README.md`](deploy/profiling/README.md).

## Demo video

```bash
make video-demo   # records the product demo into video-demos/out/final/
```

Details, rehearsal runs, and prerequisites: [`video-demos/README.md`](video-demos/README.md).
