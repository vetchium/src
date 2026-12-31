#!/bin/sh
# Applies each migration set to a scratch PostgreSQL bootstrapped like the
# real ones, rolls it all the way back, requires the schema to be empty, and
# applies it again. Then it requires the audit trigger on every table (a
# partition has its parent's; the federation outbox history is exempt) and
# exercises it and the read-only Opening tag catalog as the application role.
# Usage: db/check-migrations.sh <postgres-image>
set -eu

postgres_image=${1:?postgres image required}
root=$(cd "$(dirname "$0")/.." && pwd)
run_id="vetchium-migration-check-$$"
. "$root/db/scratch-postgres.sh"
scratch_setup

check() {
    set_name=$1
    database="$run_id-$set_name"
    scratch_start "$database"

    echo "==> $set_name: up"
    scratch_goose "$database" "$set_name" up
    echo "==> $set_name: reset"
    scratch_goose "$database" "$set_name" reset
    leftovers=$(docker exec "$database" psql -U check -d check -tA -c "
        SELECT 'relation ' || relname FROM pg_class
        WHERE relnamespace = 'vetchium'::regnamespace
        UNION ALL
        SELECT 'type ' || typname FROM pg_type
        WHERE typnamespace = 'vetchium'::regnamespace
        UNION ALL
        SELECT 'function ' || proname FROM pg_proc
        WHERE pronamespace = 'vetchium'::regnamespace
        ORDER BY 1;")
    if [ -n "$leftovers" ]; then
        echo "$set_name: the down migration left objects behind:" >&2
        echo "$leftovers" >&2
        exit 1
    fi
    echo "==> $set_name: up again"
    scratch_goose "$database" "$set_name" up

    unguarded=$(docker exec "$database" psql -U check -d check -tA -c "
        SELECT c.relname FROM pg_class AS c
        WHERE c.relnamespace = 'vetchium'::regnamespace
          AND c.relkind IN ('r', 'p')
          AND NOT c.relispartition
          AND c.relname <> 'federation_outbox_history'
          AND NOT EXISTS (
              SELECT 1 FROM pg_trigger AS t
              WHERE t.tgrelid = c.oid AND t.tgname IN (
                  'audit_required', 'audit_marks_transaction'
              )
          )
        ORDER BY 1;")
    if [ -n "$unguarded" ]; then
        echo "$set_name: tables without the audit_required trigger:" >&2
        echo "$unguarded" >&2
        exit 1
    fi
}

# Requires country_shard_id on every table that holds data of an account
# (CS-TBL-001): last in its primary key, in every foreign key between such
# tables, never cleared by ON DELETE SET NULL, and 0 only in the two ledgers
# (CS-TBL-002). The list names the tables that hold no data of an account.
check_tenant_country_shards() {
    database="$run_id-migrations"
    echo "==> migrations: country_shard_id"
    broken=$(docker exec -i "$database" psql -U check -d check -tA \
        -v ON_ERROR_STOP=1 <<'SQL'
WITH unowned (relname) AS (
    VALUES ('account_country_shards'), ('country_shards'),
        ('admin_email_outbox'), ('admin_invitations'),
        ('admin_login_challenges'), ('admin_password_reset_tokens'),
        ('admin_permission_catalog'), ('admin_permission_implications'),
        ('admin_permissions'), ('admin_sessions'), ('admin_totp_enrollments'),
        ('admin_totp_recovery_codes'), ('admin_users'), ('capabilities'),
        ('hub_plans'), ('hub_signup_domains'), ('opening_tag_names'),
        ('opening_tags'), ('org_permission_catalog'),
        ('org_permission_implications'), ('org_plans'),
        ('org_signup_blocked_domains')
), owned AS (
    SELECT c.oid, c.relname, a.attnum
    FROM pg_class AS c
    LEFT JOIN pg_attribute AS a ON a.attrelid = c.oid
        AND a.attname = 'country_shard_id' AND NOT a.attisdropped
    WHERE c.relnamespace = 'vetchium'::regnamespace
      AND c.relkind IN ('r', 'p')
      AND NOT c.relispartition
      AND c.relname NOT IN (SELECT relname FROM unowned)
)
SELECT o.relname || ': no country_shard_id column'
FROM owned AS o
WHERE o.attnum IS NULL
UNION ALL
SELECT o.relname || ': the primary key does not end in country_shard_id'
FROM owned AS o
WHERE o.attnum IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM pg_constraint AS k
    WHERE k.conrelid = o.oid AND k.contype = 'p'
      AND k.conkey[cardinality(k.conkey)] = o.attnum
)
UNION ALL
SELECT o.relname || ': ' || k.conname || ' omits country_shard_id'
FROM owned AS o
JOIN pg_constraint AS k ON k.conrelid = o.oid AND k.contype = 'f'
    AND k.conparentid = 0
JOIN owned AS parent ON parent.oid = k.confrelid
WHERE NOT EXISTS (
    SELECT 1 FROM generate_subscripts(k.conkey, 1) AS i
    WHERE k.conkey[i] = o.attnum AND k.confkey[i] = parent.attnum
)
UNION ALL
SELECT o.relname || ': ' || k.conname || ' clears country_shard_id'
FROM owned AS o
JOIN pg_constraint AS k ON k.conrelid = o.oid AND k.contype = 'f'
    AND (k.confdeltype IN ('n', 'd') OR k.confupdtype IN ('n', 'd'))
WHERE o.attnum = ANY (CASE
    WHEN cardinality(k.confdelsetcols) > 0 AND k.confupdtype NOT IN ('n', 'd')
        THEN k.confdelsetcols
    ELSE k.conkey
END)
UNION ALL
SELECT o.relname || ': no constraint that limits country_shard_id to '
    || allowed.rule
FROM owned AS o
CROSS JOIN LATERAL (
    SELECT CASE
        WHEN o.relname IN ('audit_events', 'idempotency_ledger')
            THEN 'country_shard_id >= 0'
        ELSE 'country_shard_id > 0'
    END AS rule
) AS allowed
WHERE o.attnum IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM pg_constraint AS k
    WHERE k.conrelid = o.oid AND k.contype = 'c'
      AND pg_get_constraintdef(k.oid) = 'CHECK ((' || allowed.rule || '))'
)
UNION ALL
-- CS-WRT-004. Read every table with the column, not only the owned ones: the
-- two copies of the directory are the only tables that may go without.
SELECT c.relname || ': no ' || required.tgname || ' trigger'
FROM pg_class AS c
JOIN pg_attribute AS a ON a.attrelid = c.oid
    AND a.attname = 'country_shard_id' AND NOT a.attisdropped
CROSS JOIN (
    VALUES ('country_shard_insert'), ('country_shard_update'),
        ('country_shard_delete')
) AS required (tgname)
WHERE c.relnamespace = 'vetchium'::regnamespace
  AND c.relkind IN ('r', 'p')
  AND NOT c.relispartition
  AND c.relname NOT IN ('country_shards', 'account_country_shards')
  AND NOT EXISTS (
      SELECT 1 FROM pg_trigger AS t
      WHERE t.tgrelid = c.oid AND t.tgname = required.tgname
        AND t.tgenabled = 'O'
        AND t.tgfoid = 'vetchium.require_country_shard'::regproc
  )
ORDER BY 1;
SQL
    )
    if [ -n "$broken" ]; then
        echo "tables that break the country_shard_id rules:" >&2
        echo "$broken" >&2
        exit 1
    fi
}

# Runs SQL as the application role, which the audit triggers govern.
as_app() {
    docker exec -i -e PGPASSWORD=check-app-password "$1" \
        psql -h 127.0.0.1 -U vetchium_app -d check -v ON_ERROR_STOP=1 -qtA
}

expect_accepted() {
    if ! output=$(as_app "$1" 2>&1); then
        echo "app role check: $2 was refused: $output" >&2
        exit 1
    fi
}

expect_refused() {
    if output=$(as_app "$1" 2>&1); then
        echo "app role check: $2 was accepted" >&2
        exit 1
    fi
    case "$output" in
    *"without an audit event"*) ;;
    *)
        echo "app role check: $2 failed for another reason: $output" >&2
        exit 1
        ;;
    esac
}

expect_denied() {
    if output=$(as_app "$1" 2>&1); then
        echo "app role check: $2 was accepted" >&2
        exit 1
    fi
    case "$output" in
    *"permission denied"*) ;;
    *)
        echo "app role check: $2 failed for another reason: $output" >&2
        exit 1
        ;;
    esac
}

check_tenant_audit() {
    database="$run_id-migrations"
    echo "==> migrations: audit enforcement"
    expect_refused "$database" "an unaudited write" <<'SQL'
INSERT INTO vetchium.hub_signup_domains (domain) VALUES ('unaudited.example');
SQL
    expect_refused "$database" "an audit event rolled back to a savepoint" <<'SQL'
BEGIN;
INSERT INTO vetchium.hub_signup_domains (domain) VALUES ('savepoint.example');
SELECT vetchium.use_country_shard(0);
SAVEPOINT audit;
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, source
) VALUES ('check', 'check', 'check', 'check', 'check', 'check');
ROLLBACK TO SAVEPOINT audit;
COMMIT;
SQL
    expect_accepted "$database" "an audited write" <<'SQL'
BEGIN;
INSERT INTO vetchium.hub_signup_domains (domain) VALUES ('audited.example');
SELECT vetchium.use_country_shard(0);
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, source
) VALUES ('check', 'check', 'check', 'check', 'check', 'check');
COMMIT;
SQL
    expect_denied "$database" "deleting an audit event" <<'SQL'
DELETE FROM vetchium.audit_events;
SQL
    expect_denied "$database" "updating an audit event" <<'SQL'
UPDATE vetchium.audit_events SET action = 'rewritten';
SQL
    expect_accepted "$database" "a write that changed no rows" <<'SQL'
UPDATE vetchium.hub_signup_domains SET updated_at = now() WHERE false;
SQL
    expect_accepted "$database" "an idempotency ledger write" <<'SQL'
BEGIN;
SELECT vetchium.use_country_shard(0);
INSERT INTO vetchium.idempotency_ledger (
    operation, binding_id, idempotency_key, request_digest, expires_at
) VALUES (
    'check', 'check', 'check', sha256('check'), now() + interval '1 hour'
);
COMMIT;
SQL
}

# The federation outbox needs an audit event to enqueue only; delivery moves
# its rows to the history, which has no trigger, in any transaction.
check_tenant_outbox() {
    database="$run_id-migrations"
    echo "==> migrations: federation outbox and history"
    if output=$(as_app "$database" 2>&1 <<'SQL'
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, source
) VALUES ('check', 'check', 'check', 'check', 'check', 'check');
SQL
    ); then
        echo "app role check: a write without a country_shard was accepted" >&2
        exit 1
    fi
    case "$output" in
    *'null value in column "country_shard_id"'*) ;;
    *)
        echo "app role check: a write without a country_shard failed for another reason: $output" >&2
        exit 1
        ;;
    esac
    expect_refused "$database" "an unaudited outbox insert" <<'SQL'
BEGIN;
SELECT vetchium.use_country_shard(1);
INSERT INTO vetchium.federation_outbox (
    event_id, kind, destination_principal_type, destination_principal_did,
    aggregate_type, aggregate_id, aggregate_version, payload_bytes
) VALUES (
    gen_random_uuid(), 'check', 'org', gen_random_uuid(), 'check', 'check', 1,
    '\x7b7d'
);
COMMIT;
SQL
    expect_accepted "$database" "an audited outbox insert" <<'SQL'
BEGIN;
SELECT vetchium.use_country_shard(1);
INSERT INTO vetchium.federation_outbox (
    event_id, kind, destination_principal_type, destination_principal_did,
    aggregate_type, aggregate_id, aggregate_version, payload_bytes
) VALUES (
    gen_random_uuid(), 'check', 'org', gen_random_uuid(), 'check', 'check', 1,
    '\x7b7d'
);
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, source
) VALUES ('check', 'check', 'check', 'check', 'check', 'check');
COMMIT;
SQL
    expect_accepted "$database" "an unaudited outbox claim and move to history" <<'SQL'
BEGIN;
SELECT vetchium.use_country_shard(1);
UPDATE vetchium.federation_outbox SET attempt_count = attempt_count + 1;
WITH moved AS (
    DELETE FROM vetchium.federation_outbox RETURNING *
)
INSERT INTO vetchium.federation_outbox_history (
    event_id, kind, destination_principal_type, destination_principal_did,
    aggregate_type, aggregate_id, aggregate_version, attempt_count,
    enqueued_at, delivered_at, outcome, country_shard_id
)
SELECT event_id, kind, destination_principal_type, destination_principal_did,
    aggregate_type, aggregate_id, aggregate_version, attempt_count,
    created_at, now(), 'applied', country_shard_id
FROM moved;
COMMIT;
SQL
    expect_denied "$database" "updating the outbox history" <<'SQL'
UPDATE vetchium.federation_outbox_history SET kind = 'rewritten';
SQL
    expect_accepted "$database" "creating monthly partitions twice" <<'SQL'
SELECT vetchium.ensure_monthly_partitions(
    'vetchium.federation_outbox_history', 2
);
SELECT vetchium.ensure_monthly_partitions(
    'vetchium.federation_outbox_history', 2
);
SQL
    if output=$(as_app "$database" 2>&1 <<'SQL'
SELECT vetchium.ensure_monthly_partitions('vetchium.hub_users', 1);
SQL
    ); then
        echo "app role check: a partition of a table outside the allowlist was created" >&2
        exit 1
    fi
    case "$output" in
    *"is not partitioned by month"*) ;;
    *)
        echo "app role check: the partition allowlist failed for another reason: $output" >&2
        exit 1
        ;;
    esac
    expect_denied "$database" "deleting from an audit partition" <<'SQL'
DELETE FROM vetchium.audit_events_default;
SQL
    expect_denied "$database" "deleting from a monthly audit partition" <<SQL
DELETE FROM vetchium.audit_events_$(date -u +%Y_%m);
SQL
    expect_accepted "$database" "dropping no expired partitions" <<'SQL'
SELECT vetchium.drop_expired_partitions(
    'vetchium.audit_events', now() - interval '365 days', 'check'
);
SQL
    if output=$(as_app "$database" 2>&1 <<'SQL'
SELECT vetchium.drop_expired_partitions('vetchium.hub_users', now(), 'check');
SQL
    ); then
        echo "app role check: a partition of a table outside the allowlist was dropped" >&2
        exit 1
    fi
    case "$output" in
    *"is not partitioned by month"*) ;;
    *)
        echo "app role check: the drop allowlist failed for another reason: $output" >&2
        exit 1
        ;;
    esac
}

check_global_audit() {
    database="$run_id-global-migrations"
    echo "==> global-migrations: audit enforcement"
    expect_refused "$database" "an unaudited global write" <<'SQL'
INSERT INTO vetchium.global_outbox_events (
    aggregate_type, aggregate_id, aggregate_version, event_type, payload
) VALUES ('check', 'check', 1, 'check', '{}');
SQL
    expect_accepted "$database" "an audited global write" <<'SQL'
BEGIN;
INSERT INTO vetchium.global_outbox_events (
    aggregate_type, aggregate_id, aggregate_version, event_type, payload
) VALUES ('check', 'check', 1, 'check', '{}');
INSERT INTO vetchium.global_audit_events (
    action, entity_type, entity_id, actor_tenant_id
) VALUES ('check', 'check', 'check', 'sgp');
COMMIT;
SQL
    expect_denied "$database" "deleting a global audit event" <<'SQL'
DELETE FROM vetchium.global_audit_events;
SQL
}

# Migrations seed the Opening tag catalog; the application only reads it
# (OPN-TAG-001).
check_tenant_catalog() {
    database="$run_id-migrations"
    echo "==> migrations: read-only Opening tag catalog"
    expect_accepted "$database" "reading the Opening tag catalog" <<'SQL'
SELECT count(*) FROM vetchium.opening_tags
LEFT JOIN vetchium.opening_tag_names USING (tag_oid);
SQL
    for table in opening_tags opening_tag_names; do
        expect_denied "$database" "inserting into $table" <<SQL
INSERT INTO vetchium.$table SELECT * FROM vetchium.$table LIMIT 0;
SQL
        expect_denied "$database" "updating $table" <<SQL
UPDATE vetchium.$table SET display_name = display_name WHERE false;
SQL
        expect_denied "$database" "deleting from $table" <<SQL
DELETE FROM vetchium.$table WHERE false;
SQL
        expect_denied "$database" "truncating $table" <<SQL
TRUNCATE vetchium.$table;
SQL
    done
}

check migrations
check global-migrations
check_tenant_country_shards
check_tenant_audit
check_tenant_outbox
check_tenant_catalog
check_global_audit
