# Database

Applies to PostgreSQL access, `backend/internal/db/`, migrations, and seeds.

## Ownership

- Reach PostgreSQL only through sqlc queries; no ad hoc SQL in handlers or
  middleware (except a fixed connection probe, and the begin statement of
  `backend/internal/shardtx`, which names the transaction's `country_shard`).
- `backend/internal/db/queries/` is the source; `backend/internal/db/sqlc/` is
  generated and never edited, not even to wrap a line. `backend/sqlc.yaml`
  holds generator settings.
- Schema changes go in `db/migrations/` (tenant) or `db/global-migrations/`
  (coordinator).
- A down section drops everything its up section creates, dependents first;
  `make migration-check` applies, resets, and reapplies each set on a scratch
  database and fails on leftover objects.
- Scope a constraint to the owner of its rule; two portals with equal allowed
  values today get separate constraints.

## Queries

- Annotate `:one`, `:many`, `:exec`, or `:execrows`; query names become stable
  Go API names.
- Parameters only; never interpolate.
- Keep authorization, tenant, state, and expiry predicates in the query when
  correctness depends on an atomic decision.
- Select explicit columns.
- One read per operation (joins, CTEs, bulk parameters). Never query in a loop;
  use arrays, `ANY`, `unnest`, or joins.
- Lists use keyset pagination with a deterministic tie-breaker. `OFFSET` only
  for an explicitly bounded set, with the reason documented.
- Write predicates the intended index order can serve.

## Writes and transactions

- Instants are `timestamptz` with session time zone UTC. Plain `timestamp`
  only for a value that is deliberately not an instant.
- One logical operation is one statement where PostgreSQL can express it
  (CTEs, state predicates, `RETURNING`), not read-after-write.
- When several statements are unavoidable, run them in one transaction opened
  at the service boundary with `Queries.WithTx`; never commit part of an
  operation.
- Treat affected-row counts and `pgx.ErrNoRows` as state signals; never replace
  them with a preceding check.
- Sibling data-modifying CTEs run in no guaranteed order and do not see each
  other's rows. Never let two of them write the same key: to replace a set,
  delete only the rows that go and insert only the new ones
  (`ON CONFLICT DO NOTHING`), never delete-all and reinsert.
- Lock a parent row that only guards non-key changes or counts
  `FOR NO KEY UPDATE`: an insert of a child row runs, and a second holder
  waits. `FOR UPDATE` is for a delete or a change of a column with a unique
  key, and the query comment says which.
- A statement that waits on `FOR UPDATE` re-reads only the locked rows;
  whatever else it joins stays as it was before the wait. When a decision
  reads other tables, lock in one statement and read in the next.
- A `FOR UPDATE` CTE locks only if the plan reads it; a join whose other side
  finds no rows can skip it. Take a lock that must always happen in a plain
  `SELECT ... FOR UPDATE` of its own.
- Take a bounded batch (`LIMIT ... FOR UPDATE SKIP LOCKED`) in a
  `MATERIALIZED` CTE and join the write to it. Inside `IN (...)` or an
  inlined CTE the plan may rescan the subquery, and each rescan skips the
  rows it just locked, so one statement takes more than the limit.
- Open every write transaction of the tenant database with
  `backend/internal/shardtx` (CS-WRT-001 in
  [`country-shards.md`](country-shards.md)). `go tool namedshard`, run by
  `make test-go-static`, reports a `Begin` on a pool and a write query on
  pool-bound Queries. A function that begins a transaction on the global
  database outside the coordinator carries `//vetchium:global-database`.
- PostgreSQL refuses a second number and a row of another number (CS-WRT-004).
  The loop after the `audit_required` loop adds the three triggers of
  `vetchium.require_country_shard()`, only to the parent of a partitioned
  table: a partition takes them when it is attached, and
  `make migration-check` fails on a table without them. A session of the table
  owner is exempt; `SET ROLE vetchium_app` is not, and a cascade of the
  application is not, although it runs as the owner.
- A handler commits once per request. Two commits only where an external call
  must sit between them (an object-store upload, an identity-provider
  exchange), and then never hold a transaction open across that call. A
  handler may also commit once for each `country_shard` when one request must
  change rows of two numbers; the reason names both. An idempotent one returns
  `handlerauth.Restart`.
- `go tool singlecommit` (a `tool` in `backend/go.mod`, run by
  `make test-go-static`) enforces this: it reports a handler under
  `backend/handlers/` that, directly or through what it calls, can commit
  more than once (a pool `Begin`, a write query through pool-bound Queries,
  or a call that commits). The only escape is a
  `//vetchium:multiple-commits <reason>` line in the doc comment of the
  function whose external call or second number forces the split; never use it
  to save a transaction.
- Background work (workers, coordinator jobs) commits once per item; each
  item is one logical operation.

## Connections and timeouts

- `database.maxConnections` in the tenant config (`maxConnections` in the
  coordinator config) sets each service's pgx pool; `db.Connect` applies it
  and every key is required and positive. pgx otherwise uses the CPU count.
  Tenant values: `hubAPI` 20, `orgsAPI` 10, `meshAPI` 10, `workers` 10,
  `adminAPI` 5, `mcpServer` 5, coordinator 10.
- `max_connections` is PostgreSQL's default of 100, and profiling sets at
  least 200. One tenant's pools, times each service's replica count, stay at
  or below 70% of it; `TestCheckedInConfigs` caps one replica of each service
  at 70 (60 today), which leaves 40 for migrations, exporters, and
  administrators.
- The migrations set `statement_timeout` 30s, `lock_timeout` 10s, and
  `idle_in_transaction_session_timeout` 60s on `vetchium_app` with
  `ALTER ROLE ... IN DATABASE` for the current database (a `DO` block; the
  runner is the PostgreSQL administrator; a cluster-wide `ALTER ROLE` collides
  when migrations of several databases run at once); the table owner has
  none. A job whose statement can exceed 30 s works in batches.

## Audit trail

- Every operation that commits an insert, update, or delete of application
  data writes at least one audit event in the same transaction, whatever the
  caller (portal API, mesh, worker). Exempt: the audit table itself,
  migrations, the replay ledgers (`idempotency_ledger`,
  `federation_command_ledger`, `global_command_ledger`), the cache of directory
  answers `account_country_shards`, and the outbox
  ledgers: `federation_outbox` needs the mark only to insert, and its claim,
  retry, failure, and completion write no audit event of their own (a
  failure writes `federation.event.delivery-failed`);
  `federation_outbox_history` has no trigger.
- PostgreSQL enforces this. An insert into `audit_events`
  (`global_audit_events` in the coordinator) marks the transaction; the
  deferred `audit_required` constraint trigger on every other table refuses
  the commit when the application role changed rows without the mark. The
  table owner (migrations, `db-seed`, Playwright fixtures) is exempt; the
  replay ledgers and `account_country_shards` are named in
  `vetchium.require_audit()`. Every table needs
  the trigger: the loop at the end of each `00001_init.sql` adds it to the
  tables above it, and `make migration-check` fails on a table without it,
  except the outbox history and a partition, which takes its parent's. The
  `federation_outbox` trigger fires on insert only, so a batch update or
  delete queues no deferred trigger events.
- A write query that can run in a transaction of its own carries its audit
  CTE; one that only ever runs beside an audited statement may rely on it.
- Typed columns for everything used to authorize, filter, or paginate:
  - identity: event id, database-generated time, tenant;
  - subject: action name, entity type and id, useful parent ids;
  - actor: actor type and id (Hub user, Org user, admin, service, worker,
    cross-tenant caller); both authenticated and effective actor under
    delegation; the job and causing principal for automated work;
  - correlation: source, request id, idempotency or operation id, and an
    operator reason when the workflow collects one;
  - change: changed fields with before/after, or a summary with a payload
    schema version; a minimal snapshot for creates and deletes.
- Audit the logical operation, not each statement. A bulk change may use one
  event with the affected set or a bounded summary plus an operation id.
- Never store secrets, tokens, raw authorization headers, or whole request
  bodies or rows; minimize personal data (record that a sensitive field
  changed).
- Events are append-only. A replay adds no event for a change that did not
  happen again; a write that changed no rows claims no change.
- Test success (expected audit data) and failure of either write (both roll
  back), plus actor and correlation, sensitive-data exclusion, bulk, and
  replays where they apply.

## Partitions

- A table that grows without bound is partitioned by month (UTC) on its time
  column. The application role has no DDL rights, so
  `vetchium.ensure_monthly_partitions(parent regclass, months_ahead int)`, a
  `SECURITY DEFINER` function with a fixed `search_path`, creates the current
  month's partition and `months_ahead` more if missing, and returns how many
  it created. Its allowlist names the tables it serves; add a table there when
  it becomes partitioned. The migration creates the first partitions; the
  workers' `ensure-partitions` job (`workers.ensurePartitionsTimer`, daily)
  keeps the next three months ready, so a missed day or week never matters.
- The function builds each partition as a standalone table (`LIKE` the
  parent, with its constraints and indexes, and the revokes below) and then
  attaches it, which locks the parent more lightly than `CREATE ... PARTITION
  OF`. It runs under `lock_timeout` 1s: a busy parent makes the job fail fast
  and retry on its next run instead of queueing every audited write behind it.
  A month whose range already holds rows in the default partition cannot be
  attached; the function skips it with a warning, and the job logs
  `default_partition_rows` at error while a default partition holds rows.
  A new partitioned table has no `audit_required` trigger on the parent or a
  partition unless it needs one.
- Rows leave a partitioned history table by dropping a partition, not by
  `DELETE`; the application role cannot update or delete its rows.
  `vetchium.drop_expired_partitions(parent regclass, older_than timestamptz,
  audited_tenant text)` is a second `SECURITY DEFINER` function with the same
  allowlist and `lock_timeout`: it drops each monthly partition whose whole
  range ended at or before `older_than`, writes one
  `database.partition.dropped` audit event for each (partition and range) in
  the same transaction, refuses a cutoff in the future or fewer than 90 days
  in the past, and never drops a default partition. The workers'
  `drop-expired-partitions` job (`workers.dropExpiredPartitionsTimer`, daily)
  calls it with `now()` minus the retention. A table added to one allowlist
  goes into both.
- `audit_events` is partitioned by month on `created_at`; its primary key is
  `(created_at, audit_event_id)` and nothing references an event. A page
  keyset is `(created_at, audit_event_id)`, never the id alone.
  `audit_events_default` and `federation_outbox_history_default` take a row
  that no monthly partition holds, so an audit write or a delivery never
  fails; retention never drops them. Every partition the function creates
  has `UPDATE`, `DELETE`, and `TRUNCATE` revoked from `vetchium_app`.
  `global_audit_events` stays unpartitioned and unpruned: the coordinator is a
  separate database with its own config, and it audits only directory
  commands, which grow with sign-ups and aliases, not with content.
- Retention is configured in `retention.auditEvents` and
  `retention.federationHistory`, both `8760h` (365 days) in every shipped
  config, and each is at least `2160h` (90 days): the config loader refuses a
  smaller value and `drop_expired_partitions` refuses a cutoff inside 90 days,
  so a typo never drops recent history. A partition is dropped when its whole
  month is older than the value, so a row may outlive it by up to a month.
  The prune jobs for tables that are not partitioned
  (`prune-federation-history`, `workers.pruneFederationHistoryTimer`, daily)
  delete at most 1,000 rows per commit of one table, with one audit event per
  commit, and each scan has an index.

## Generation

- sqlc is pinned to `v1.29.0` in the Makefile. Its output
  (`backend/internal/db/sqlc/`, `backend/internal/globaldb/sqlc/`) is
  git-ignored and never committed.
- `make sqlc` empties both directories and the two under
  `backend/cmd/profiling-seed/internal/`, then regenerates them; `make dev`,
  `make backend`, the seed targets, and every Go test target run it first.
  Run it after changing queries, migrations, or settings.
- Docker builds regenerate sqlc from source; `.dockerignore` keeps local
  output out of the build context.

## Avoid

- No `ALTER TABLE` or data-fixing `UPDATE` migrations: pre-production, data
  may be thrown away when the schema changes.
- Index every list's keyset order and every worker's scan; no other
  performance indexes until profiling. An index that enforces a constraint is
  fine.

## Bootstrap

On an empty volume, the PostgreSQL image runs `initdb`, then
`db/bootstrap/entrypoint.sh` (reads `APP_POSTGRES_PASSWORD_FILE`), then
`db/bootstrap/init.sql` as `POSTGRES_USER`: it creates the `vetchium_app`
login and `vetchium` schema, hardens schema access, and sets default
privileges. A separate container then runs the Goose migrations.

- Bootstrap never reruns; a `db/bootstrap/` change needs an explicit upgrade
  procedure for existing databases.
- Changing the password secret does not change the role; rotate both together.

## Development fixtures

- No production data in the repository; no fixtures in migrations other than
  the `test.test` Hub signup domain (`hub-signup.md`).
- `db/db-seed/<tenant>.sql`: plain table content, re-runnable (restores
  fixture passwords, keeps granted access and state).
- `backend/cmd/dev-seed`: fixtures that must pass API validation,
  authorization, or audit. It signs in as an administrator `db-seed` created.
  `DEV_SEED_MODE` is `domains` (Hub signup allowlist; default), `hub-profiles`
  (`dev/hub-seed-profiles/`), `orgs` (hiring companies `org1` to
  `org3.<tenant>.test`), `applications` (pipeline templates and Hub users'
  applications in every state the portal APIs reach; run after the two
  before it), `posts` (timeline posts, threads, quotes, a block, a mute, and Articles;
  run after `applications`), or `marketplace` (MKT-TST-003; run last). The
  last five need a fresh stack. `accounts` (`make dev-accounts`, the last step
  of `make dev-seed`) prints every account read back from the tenant
  databases; never keep a second list of seeded accounts. An expired offer and
  a removed application need the clock, so no fixture holds one.
- Run `dev-seed` from a Makefile seed target through `$(dev_seed_run)` and
  `$(dev_seed_cmd)`, so `make docker-seed` runs the step in the
  `dev-runner` image.
- `deu` has no `manager@deu.test` on purpose: Playwright provokes the
  last-manager refusal there.

## Integration tests

- A Go test that needs PostgreSQL reads `TENANT_DATABASE_URL` or
  `GLOBAL_DATABASE_URL` (the owner role of a migrated database), skips when it
  is unset, and seeds and removes its own rows; the database holds only what
  migrations create.
- `make test-go` supplies both through `db/with-scratch-databases.sh` and runs
  the packages that read either one at a time. A test that claims or counts
  rows beyond its own seeds, like the outbox deliverer's, never calls
  `t.Parallel`.
