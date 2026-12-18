# T07 Deploy: Add the profiling dashboards

## Requirements

PRF-MON-002, PRF-MON-003

## Guides

`agent-guides/profiling.md`, `writing.md`.

## Exemplars

- `dev/observability/grafana/dashboards/vetchium.json` and
  `dev/observability/grafana/provisioning/` (datasource uid, folder, panel
  style).
- `deploy/profiling/monitoring.json` and `deploy/profiling/monitoring/scrape.yml.template` (T03).

## Steps

1. Add `deploy/profiling/monitoring/grafana/provisioning/datasources/victoriametrics.yml`
   and `.../dashboards/profiling.yml` (provider for
   `/etc/grafana/dashboards`), reusing the dev datasource uid so
   `vetchium.json` works unchanged.
2. Add `deploy/profiling/monitoring/grafana/dashboards/profiling-hosts.json`:
   variable `tenant`; panels for host CPU, load, memory, disk I/O, disk usage,
   network (node exporter), and per-container CPU and memory (cAdvisor,
   grouped by container name).
3. Add `profiling-postgres.json`: variable `tenant`; active and idle
   connections, transactions per second, commits and rollbacks, cache hit
   ratio, rows fetched, inserted, updated, deleted, deadlocks, temp bytes,
   database size, and a table of the 20 statements with the highest mean and
   total time from the `pg_stat_statements` collector.
4. Add `profiling-k6.json`: virtual users, iterations per second, request
   rate, failure rate, `http_req_duration` p50, p95, p99 by `name`, and by
   `region` and `cross_region`, plus checks passed and failed. Use the metric
   names k6's `experimental-prometheus-rw` output writes (`k6_http_req_duration_p99`
   and so on; confirm against the k6 documentation for the pinned version).
5. Mount the dev `vetchium.json` read-only in `monitoring.json` beside these
   files; do not copy it.

## Tests

- `make -C deploy/profiling monitoring` with a sample `.state/scrape.yml`
  starts; Grafana's `/api/search` lists all four dashboards; every dashboard
  loads without a datasource error (`/api/dashboards/uid/<uid>`).

## Checks

`make repository-json-check`, `make fmt`, `git diff --check`.

## Acceptance

- The four dashboards show data once hosts and k6 report.

## Carried over
