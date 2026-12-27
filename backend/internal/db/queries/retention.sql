-- Each statement deletes at most batch rows older than retention_seconds by
-- the database clock and returns the count; the worker audits the batch in
-- the same transaction. SKIP LOCKED keeps a prune off rows a handler holds;
-- the materialized CTE makes the LIMIT apply once.

-- name: DeleteExpiredFederationInbox :execrows
WITH doomed AS MATERIALIZED (
    SELECT i.event_id
    FROM vetchium.federation_inbox AS i
    WHERE i.received_at
        < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
      AND i.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY i.received_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
)
DELETE FROM vetchium.federation_inbox
WHERE event_id IN (SELECT event_id FROM doomed)
  AND federation_inbox.country_shard_id = sqlc.arg(country_shard_id);

-- name: DeleteStaleFederationEventWatermarks :execrows
WITH stale AS MATERIALIZED (
    SELECT s.kind, s.destination_principal_did, s.origin_principal_did,
        s.aggregate_type, s.aggregate_id
    FROM vetchium.federation_event_watermarks AS s
    WHERE s.updated_at
        < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
      AND s.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY s.updated_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
)
DELETE FROM vetchium.federation_event_watermarks AS w
USING stale
WHERE w.kind = stale.kind
  AND w.destination_principal_did = stale.destination_principal_did
  AND w.origin_principal_did = stale.origin_principal_did
  AND w.aggregate_type = stale.aggregate_type
  AND w.aggregate_id = stale.aggregate_id
  AND w.country_shard_id = sqlc.arg(country_shard_id);

-- name: DeleteStaleFederationShardEventWatermarks :execrows
WITH stale AS MATERIALIZED (
    SELECT s.kind, s.origin_principal_did, s.aggregate_type, s.aggregate_id
    FROM vetchium.federation_shard_event_watermarks AS s
    WHERE s.updated_at
        < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
      AND s.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY s.updated_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
)
DELETE FROM vetchium.federation_shard_event_watermarks AS w
USING stale
WHERE w.kind = stale.kind
  AND w.origin_principal_did = stale.origin_principal_did
  AND w.aggregate_type = stale.aggregate_type
  AND w.aggregate_id = stale.aggregate_id
  AND w.country_shard_id = sqlc.arg(country_shard_id);

-- Failed rows by the time they failed; pending rows that are still undelivered
-- after the retention (the delivery age limit fails them long before) by
-- their age. A row a deliverer holds a lease on stays.
-- name: DeleteExpiredFederationOutbox :execrows
WITH doomed AS MATERIALIZED (
    SELECT o.event_id
    FROM vetchium.federation_outbox AS o
    WHERE o.country_shard_id = sqlc.arg(country_shard_id)
      AND ((o.failed_at IS NOT NULL
            AND o.failed_at < now()
                - make_interval(secs => sqlc.arg(retention_seconds)::float8))
        OR (o.failed_at IS NULL
            AND o.created_at < now()
                - make_interval(secs => sqlc.arg(retention_seconds)::float8)
            AND (o.leased_until IS NULL OR o.leased_until <= now())))
    ORDER BY o.created_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
)
DELETE FROM vetchium.federation_outbox
WHERE event_id IN (SELECT event_id FROM doomed)
  AND federation_outbox.country_shard_id = sqlc.arg(country_shard_id);

-- name: ListExpiredFederationInboxShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.federation_inbox
WHERE received_at < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8);

-- name: ListStaleFederationEventWatermarkShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.federation_event_watermarks
WHERE updated_at < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8);

-- name: ListStaleFederationShardEventWatermarkShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.federation_shard_event_watermarks
WHERE updated_at < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8);

-- name: ListExpiredFederationOutboxShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.federation_outbox
WHERE (failed_at IS NOT NULL
        AND failed_at < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8))
    OR (failed_at IS NULL
        AND created_at < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
        AND (leased_until IS NULL OR leased_until <= now()));
