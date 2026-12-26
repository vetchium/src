-- name: LockIdempotency :exec
SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0));

-- name: DeleteExpiredIdempotency :exec
-- Deletes only the row that this transaction's number can write; an expired row
-- of another number stays for PruneExpiredIdempotency. LockIdempotency, not the
-- primary key, keeps (operation, binding, key) unique.
DELETE FROM vetchium.idempotency_ledger
WHERE operation = $1
  AND binding_id = $2
  AND idempotency_key = $3
  AND country_shard_id = vetchium.current_country_shard_id()
  AND expires_at <= now();

-- name: GetIdempotency :one
-- A replay finds its row whatever number the row has.
SELECT request_digest, response_status, response_ciphertext, expires_at,
    country_shard_id
FROM vetchium.idempotency_ledger
WHERE operation = $1
  AND binding_id = $2
  AND idempotency_key = $3
  AND expires_at > now()
FOR UPDATE;

-- name: CreateIdempotency :exec
INSERT INTO vetchium.idempotency_ledger (
    operation,
    binding_id,
    idempotency_key,
    request_digest,
    expires_at
)
VALUES ($1, $2, $3, $4, $5);

-- name: CompleteIdempotency :exec
UPDATE vetchium.idempotency_ledger
SET response_status = $4,
    response_ciphertext = $5
WHERE operation = $1
  AND binding_id = $2
  AND idempotency_key = $3
  AND country_shard_id = vetchium.current_country_shard_id();

-- name: DeleteIdempotency :exec
DELETE FROM vetchium.idempotency_ledger
WHERE operation = $1
  AND binding_id = $2
  AND idempotency_key = $3
  AND country_shard_id = vetchium.current_country_shard_id();

-- name: PruneExpiredIdempotency :execrows
WITH candidates AS MATERIALIZED (
    SELECT operation, binding_id, idempotency_key, country_shard_id
    FROM vetchium.idempotency_ledger AS candidate
    WHERE expires_at <= now()
      AND candidate.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY expires_at
    FOR UPDATE SKIP LOCKED
    LIMIT 1000
)
DELETE FROM vetchium.idempotency_ledger AS ledger
USING candidates
WHERE ledger.operation = candidates.operation
  AND ledger.binding_id = candidates.binding_id
  AND ledger.idempotency_key = candidates.idempotency_key
  AND ledger.country_shard_id = candidates.country_shard_id;

-- name: IdempotencyRecorded :one
-- Tells, without a lock, whether a live record answers this key. A handler
-- that reads another tenant before its transaction uses it to skip that read
-- on a replay.
SELECT EXISTS (
    SELECT 1 FROM vetchium.idempotency_ledger
    WHERE operation = $1
      AND binding_id = $2
      AND idempotency_key = $3
      AND expires_at > now()
)::boolean AS recorded;

-- name: ListExpiredIdempotencyShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.idempotency_ledger
WHERE expires_at <= now();
