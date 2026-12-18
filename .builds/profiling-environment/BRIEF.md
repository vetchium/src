# Profiling environment brief

## Summary

The developer measures how many users, posts, Openings, and applications one
tenant host carries. A new `profiling` environment runs on three hosts that
already have Docker: one global host (coordinator) and two tenant hosts
(`sgp`, `deu`), so cross-tenant flows run over the real mesh. One make target
on the control host takes the three IPs, connects over SSH, and deploys from
scratch with images from ghcr.io. A Go seeder writes accounts and long-lived
sessions straight into the databases. k6, run on the control host, creates
content through the APIs and generates load. VictoriaMetrics and Grafana on
the control host show k6, API, database, host, and container metrics. It
leaves out TLS, DNS, portals, AI, snapshots, and firewall changes.

The specification is [`agent-guides/profiling.md`](../../agent-guides/profiling.md).

## Questions and answers

| Question | Answer |
| --- | --- |
| Reuse production deployment files? | No. A new `profiling` environment. |
| Hosts | Three: global, `sgp`, `deu`. Cross-tenant features need two tenants. |
| Runtime on hosts | Docker Compose. |
| Images | Pulled from ghcr.io. The developer makes the packages public. |
| Host prerequisites | Docker and Compose already installed. |
| Ingress | Plain HTTP by IP. |
| Where monitoring runs | The control host, the machine that runs make. Never hardcode "laptop". |
| Metrics store | VictoriaMetrics, one store; k6 remote-writes into it. |
| Sizing | Tuned to the host; no production memory caps. |
| Where load runs | The control host, on the same network as the hosts. |
| Load tool | k6. |
| Account seeding | Direct SQL into tenant and global databases; no API, no mail. |
| Sessions | Minted session rows; tokens in a file for k6. |
| Content | Through the APIs, driven by k6. |
| Mail | A lightweight SMTP sink. |
| Workloads | Hub timeline and posts, Openings and applications, Org hiring pipeline. |
| Datasets | Always from scratch. |
| Firewalls | Untouched. |

## API and UI

No new product API or portal screen. New developer surface:

| Surface | What |
| --- | --- |
| `make profiling GLOBAL_IP= SGP_IP= DEU_IP=` | deploy from scratch |
| `make profiling-seed` | seed accounts and sessions |
| `make profiling-load SCENARIO=` | run a k6 scenario |
| `make profiling-info`, `make profiling-clean` | print URLs, remove everything |
| `make profiling-k6-check` | type-check the k6 scenarios |
| Grafana `http://127.0.0.1:28090` | dashboards |

## Out of scope

TLS, DNS, Hub and Orgs portals, AI models, dataset snapshots, firewall
changes, creating the hosts, and verification on real hosts inside this
build (the developer runs that with real IPs).
