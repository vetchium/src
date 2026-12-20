-- Creates the current and following months' partitions of a table in the
-- function's allowlist, and returns how many it created.
-- name: EnsureMonthlyPartitions :one
SELECT vetchium.ensure_monthly_partitions(
    sqlc.arg(parent)::text::regclass, sqlc.arg(months_ahead)::int
)::int AS created;

-- Drops the monthly partitions of a table in the function's allowlist whose
-- whole range ended before now() - retention_seconds, writes one audit event
-- for each, and returns how many it dropped.
-- name: DropExpiredPartitions :one
SELECT vetchium.drop_expired_partitions(
    sqlc.arg(parent)::text::regclass,
    now() - make_interval(secs => sqlc.arg(retention_seconds)::float8),
    sqlc.arg(tenant_id)::text
)::int AS dropped;
