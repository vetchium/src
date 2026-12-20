-- Creates the current and following months' partitions of a table in the
-- function's allowlist, and returns how many it created.
-- name: EnsureMonthlyPartitions :one
SELECT vetchium.ensure_monthly_partitions(
    sqlc.arg(parent)::text::regclass, sqlc.arg(months_ahead)::int
)::int AS created;
