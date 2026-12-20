# Database throughput: decisions and plan

The developer settled these decisions on 2026-12-19. They come from profiling
run `20261219T101427Z` (`seed-content`, then `timeline`, on three local VMs)
and from a read of every query in `backend/internal/db/queries/`. The reply
design of C3 and C4 is built; its rules are in
[`posts.md`](../agent-guides/posts.md) (PST-RPL-007, PST-RPL-014, PST-TL-003).
Its caps do not stay exact (D1).

## 1. Measurements

VictoriaMetrics kept the run's metrics. The numbers are for `sgp`.

| Measurement | Value |
| --- | --- |
| Connection pool size, every service | 4: pgx defaults to the CPU count when `pool_max_conns` is not set |
| hub-api acquires that found no idle connection | 103,923 of 120,586, all during `seed-content` |
| hub-api time spent waiting for a connection | 523 s; PostgreSQL executed statements for 100 s in the whole run |
| Outbox delivery rate | flat at about 18 events/s for 15 minutes |
| Outbox backlog after the fan-out burst | about 33,000 events |
| `audit_events` inserts | 120,364, about 4 times the next table |
| `hub_users` updates | 10,064, one for each follow (`follower_count`) |
| Deadlocks | 18, all a reply against the fan-out job (fixed by C3) |

Not verified:

- The VMs did not answer SSH, so no new run and no `EXPLAIN` ran.
- `postgres-exporter` stored query IDs without query text. The slowest
  statement (1,729 calls, 15.6 ms mean) is probably the reply's `FOR UPDATE`
  wait on the post. Its call count is the only evidence.
- 1,000 Hub users and 20 Orgs per region are too few to show plans at scale.

## 2. Product decisions

| # | Decision | Value | What it removes |
| --- | --- | --- | --- |
| D1 | Daily caps and the following limit are enforced eventually | Count, then insert, with no lock. One user's parallel requests can overshoot a cap by the number still in flight | `LockHubUserForPosting` (P1, P5) |
| D2 | Post counts are approximate | Reply, quote, and repeat counts lag by up to 1 minute. Show them compact: exact below 1,000, then `1.2K`, `3.4M` | The `FOR UPDATE` on the post for every reply and quote (P2, P4) |
| D3 | The follower range lags | Up to 1 minute. The range buckets of PST-FOL-011 stay | The `hub_users` update in each follow transaction |
| D4 | The Timeline response has no `following_count` | hub-ui reads the count from `follows/list` only | One `count(*)` of up to 5,000 rows on every Timeline page |
| D5 | The Timeline size bound is enforced eventually | A Timeline can hold more than 1,000 entries until the trim job runs | `TrimHubTimeline` on every Timeline insert |
| D6 | Timeline freshness target | A new post reaches every follower's Timeline within 2 minutes, at p99, when all tenants are healthy | Lets delivery send events in batches |
| D7 | Delivery mechanics leave `audit_events` | No audit row for `delivery-claimed`, `delivered`, or `retry-scheduled` | About 3 audit rows for each delivered event |
| D8 | Retention is configurable | Default 365 days for audit events and for federation history | Unbounded growth of `audit_events`, `federation_outbox`, `federation_inbox`, and `federation_event_watermarks` |

Notes:

- D1 for follows: `lockUser` in `backend/internal/hubfollows/hubfollows.go`
  keeps its advisory lock, because the lock fixes the row lock order of
  follows and blocks. The follow cap count runs inside that lock, so the
  follow caps stay exact at no extra cost.
- D7: the outbox row keeps `attempt_count`, `last_error`, and
  `delivered_at`; logs and metrics keep each attempt. These audit rows name
  the worker as the actor and repeat what the outbox row holds, so they add
  no compliance record. `delivery-failed` stays audited, because an operator
  must act on it. `federation.event.received` stays, because it covers the
  writes of the receiving handler.
- D8: the sender must stop retrying an event before its receivers prune the
  receipt and the watermark. Otherwise a late redelivery applies twice or out
  of order.

## 3. Changes, in build order

Run `make profiling` after each group and compare with section 1.

| # | Change | Where | Done when |
| --- | --- | --- | --- |
| C1 | Set `pool_max_conns` for each service in its config: 20 for hub-api, sized so the sum of every service stays below `max_connections` (100 by default) | `backend/internal/db/db.go`, `config/`, `deploy/*/<region>/config.json` | hub-api acquire wait is near 0 during `seed-content` |
| C2 | Set `statement_timeout`, `lock_timeout`, and `idle_in_transaction_session_timeout` on `vetchium_app` | `db/migrations/`, `database.md` | The values are in the migration and the guide |
| C3 | Remove `LockHubUserForPosting`. Build the insert-only reply path with no cap lock (`posts.md`) | `backend/handlers/hub/posts/posts.go`, `backend/internal/hubreplies/` | 0 deadlocks; replies to one post run in parallel |
| C4 | Move counters off hot rows. Post counts go through `hub_post_count_deltas` and a count worker. Follows insert a follower delta; the same worker applies it to a narrow `hub_user_counters` table | `db/migrations/`, `hubfollows`, `hubreplies`, `hubquotes`, `hubrepeats`, `workers` | `hub_users` updates stay near 0 while users follow |
| C5 | Drop `following_count` from the Timeline response. Trim each Timeline to 1,000 entries in the `trim-hub-timelines` job, beside the 90-day trim, and run that job hourly instead of daily | `typespec/`, `backend/handlers/hub/posts/timeline.go`, `hubfollows`, `hub_timeline.sql` | No trim and no count in the Timeline write and read paths |
| C6 | Deliver in batches. Claim up to 100 due rows with `SKIP LOCKED`, group them by destination tenant, send one relay call for each group, and repeat without a pause while batches are full. Run more than one loop at a time | `backend/internal/federation/events/deliverer.go`, a batch relay route in the mesh contract | Delivery keeps up with the `seed-content` insert rate |
| C7 | Move each delivered row to a `federation_outbox_history` table, partitioned by month, in one `DELETE … RETURNING`. Exempt the outbox and its history from `require_audit()` for delivery updates | `federation.sql`, `db/migrations/`, `database.md` | The outbox holds only undelivered rows |
| C8 | Fan out per tenant. Send one `hub-timeline-post-added` event for each tenant that has followers. The receiving tenant fans out from `hub_relationship_copies`, with an index on `(remote_hub_user_did) WHERE follow_state IN ('pending', 'following')` | `fanout`, `hubfollows`, `typespec/` federation contract | One event for each post and tenant; no per-follower watermark |
| C9 | Add retention. Add the config keys, a prune job for each table in bounded batches, and an age limit after which the sender marks an event failed. Partition `audit_events` by month; its primary key becomes `(created_at, audit_event_id)` | `appconfig`, `workers`, `db/migrations/` | Old partitions are dropped; no table grows without bound |
| C10 | Use `uuidv7()` for append-heavy keys: `audit_events`, sessions, and the outbox event IDs, which `dbvalue.NewUUID` makes as v4 today | `db/migrations/`, `backend/internal/dbvalue/` | New rows of those tables get v7 IDs |
| C11 | Add the foreign-key indexes that reads use: `hub_work_experiences`, `hub_certifications`, and `hub_educational_qualifications` on `hub_user_did`; `hub_sessions (hub_user_did)`; `org_sessions (org_user_id)` | `db/migrations/` | The indexes exist; actor columns such as `created_by` stay unindexed |
| C12 | Measure the deferred `audit_required` trigger cost on a 1,000-row fan-out commit | profiling | The cost is known. If it is high, decide whether production keeps the trigger |

C12 result (`TestAuditTriggerCost`, `backend/internal/db/audit_trigger_cost_test.go`):
a scratch PostgreSQL 19.0 container under Docker Desktop on an Apple M3 Pro
(12 CPUs), not a profiling VM. One transaction as `vetchium_app` inserts one
post's 1,000 `hub_timeline_entries` rows and one audit event; the control
writes the same rows to a copy of the table with the same primary key,
indexes, and foreign key but no `audit_required` trigger. 300 runs for each
variant, alternating which goes first, after 5 warm-up runs:

| Phase | With trigger (median / p95) | Without (median / p95) | Median delta |
| --- | --- | --- | --- |
| Insert statements | 13.02 / 16.12 ms | 13.07 / 15.79 ms | -0.05 ms (-0.4 %) |
| Commit | 1.26 / 3.86 ms | 0.86 / 7.16 ms | +0.40 ms (+46 %) |
| Total | 14.42 / 19.92 ms | 14.09 / 20.05 ms | +0.33 ms (+2.4 %) |

A run of 100 gave the same shape (total +0.31 ms, +2.1 %). The deferred check
queues 1,000 trigger events and runs them at commit, about 0.4 µs a row. The
commit share is large only because the commit is small; the whole
transaction grows by about 2 %, under the 10 % threshold, so the cost does not
look high. The developer decides whether production keeps the trigger. A
profiling VM with a larger table and concurrent writers may differ.

Leave the Org-side full scans (`org_opening_stages`, `org_openings`,
`org_users`) alone until a run with a larger seed. Those tables hold about 200
rows, so a full scan is the correct plan today.

## 4. Rules to change

| File | Rule | Change |
| --- | --- | --- |
| `agent-guides/posts.md` | PST-POS-003, PST-RPL-001, follow caps | Caps are enforced eventually and can overshoot by in-flight requests |
| `agent-guides/posts.md` | PST-FOL-010 | The follower count is applied by a worker and lags by up to 1 minute |
| `agent-guides/posts.md` | PST-RPL-014, quote and repeat counts | Counts are applied by a worker and lag by up to 1 minute |
| `agent-guides/posts.md` | PST-TL-005 | The receiver no longer trims; the trim job enforces the 1,000-entry bound |
| `agent-guides/posts.md` | PST-TL-008 | The job runs hourly and also trims each Timeline to the newest 1,000 entries |
| `agent-guides/posts.md` | PST-TL-006 | The Timeline response has no `following_count` |
| `agent-guides/posts.md` | PST-TL-003, PST-TL-009 | Fan-out sends one event for each post and tenant; freshness target 2 minutes |
| `agent-guides/database.md` | Audit rule | The outbox and its history are exempt ledgers for delivery updates; add the timeouts and the retention keys |
| `agent-guides/federation.md` | Delivery | Batch relay; the age limit after which the sender stops retrying |

## 5. Open items

- Check whether a region's law needs audit events kept longer than 365 days
  before production uses the default.
- Make `postgres-exporter` store query text for the next run. Check the flag
  name in v0.17.1 first.
- Run `make profiling` with `HUB_USERS=100000` to check plans at scale.
