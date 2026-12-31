-- One-way blocks and mutes between Hub users (agent-guides/posts.md,
-- Relationships, blocks, and mutes). The blocker's or muter's tenant holds
-- them; a block is a flag on hub_relationships. A write that runs
-- alone carries its audit event; the audit never holds words.

-- A block is a flag on the pair's relationship row (PST-REL-001). The caller
-- holds the row lock (LockHubRelationship) so the follower flag it reports is
-- the one the block clears. A block that changes nothing reports zero rows.
-- name: InsertHubUserBlock :one
WITH prev AS (
    SELECT r.is_follower
    FROM vetchium.hub_relationships AS r
    WHERE r.local_hub_user_did = sqlc.arg(blocker_hub_user_did)
      AND r.remote_hub_user_did = sqlc.arg(blocked_hub_user_did)
), changed AS (
    INSERT INTO vetchium.hub_relationships AS r (
        local_hub_user_did, remote_hub_user_did, remote_handle,
        remote_country_shard_id, is_blocked, blocked_at
    )
    VALUES (
        sqlc.arg(blocker_hub_user_did), sqlc.arg(blocked_hub_user_did),
        sqlc.arg(blocked_handle), sqlc.arg(blocked_country_shard_id), true,
        now()
    )
    ON CONFLICT (local_hub_user_did, remote_hub_user_did, country_shard_id) DO UPDATE
    SET is_blocked = true,
        blocked_at = now(),
        is_follower = false,
        followed_at = NULL,
        remote_handle = excluded.remote_handle,
        remote_country_shard_id = excluded.remote_country_shard_id,
        version = r.version + 1
    WHERE NOT r.is_blocked
    RETURNING r.local_hub_user_did, r.remote_hub_user_did, r.version
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.block.created', 'hub_user_block',
        changed.remote_hub_user_did::text, 'hub_user',
        changed.local_hub_user_did::text, changed.local_hub_user_did,
        'hub-api', sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1)
    FROM changed
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM changed)::bigint AS inserted_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows,
    COALESCE((SELECT bool_or(prev.is_follower) FROM prev), false)::boolean
        AS was_follower,
    COALESCE((SELECT max(changed.version) FROM changed), 0)::bigint AS version;

-- name: DeleteHubUserBlock :one
WITH changed AS (
    UPDATE vetchium.hub_relationships AS r
    SET is_blocked = false, blocked_at = NULL, version = r.version + 1
    WHERE r.local_hub_user_did = sqlc.arg(blocker_hub_user_did)
      AND r.remote_hub_user_did = sqlc.arg(blocked_hub_user_did)
      AND r.is_blocked
    RETURNING r.local_hub_user_did, r.remote_hub_user_did, r.version
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.block.deleted', 'hub_user_block',
        changed.remote_hub_user_did::text, 'hub_user',
        changed.local_hub_user_did::text, changed.local_hub_user_did,
        'hub-api', sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1)
    FROM changed
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM changed)::bigint AS deleted_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows,
    COALESCE((SELECT max(changed.version) FROM changed), 0)::bigint AS version;

-- name: ListHubUserBlocks :many
SELECT r.remote_hub_user_did AS blocked_hub_user_did,
    r.remote_handle AS blocked_handle,
    r.remote_country_shard_id AS blocked_country_shard_id,
    r.blocked_at AS created_at
FROM vetchium.hub_relationships AS r
WHERE r.local_hub_user_did = sqlc.arg(blocker_hub_user_did)
  AND r.is_blocked
  AND (
        sqlc.narg(before_created_at)::timestamptz IS NULL
        OR (r.blocked_at, r.remote_hub_user_did) < (
            sqlc.narg(before_created_at)::timestamptz,
            sqlc.narg(before_blocked_hub_user_did)::uuid
        )
    )
ORDER BY r.blocked_at DESC, r.remote_hub_user_did DESC
LIMIT sqlc.arg(page_limit);

-- name: HubUserBlockExists :one
SELECT EXISTS (
    SELECT 1 FROM vetchium.hub_relationships AS r
    WHERE r.local_hub_user_did = sqlc.arg(blocker_hub_user_did)
      AND r.remote_hub_user_did = sqlc.arg(blocked_hub_user_did)
      AND r.is_blocked
) AS block_exists;

-- name: HubUserBlockedAny :many
SELECT r.remote_hub_user_did AS blocked_hub_user_did
FROM vetchium.hub_relationships AS r
WHERE r.local_hub_user_did = sqlc.arg(blocker_hub_user_did)
  AND r.is_blocked
  AND r.remote_hub_user_did = ANY(sqlc.arg(candidate_dids)::uuid[]);

-- name: InsertHubUserMute :one
WITH inserted AS (
    INSERT INTO vetchium.hub_user_mutes (
        muter_hub_user_did, muted_hub_user_did, muted_handle,
        muted_country_shard_id
    )
    VALUES (
        sqlc.arg(muter_hub_user_did), sqlc.arg(muted_hub_user_did),
        sqlc.arg(muted_handle), sqlc.arg(muted_country_shard_id)
    )
    ON CONFLICT (muter_hub_user_did, muted_hub_user_did, country_shard_id) DO NOTHING
    RETURNING muter_hub_user_did, muted_hub_user_did
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.mute.created', 'hub_user_mute',
        inserted.muted_hub_user_did::text, 'hub_user',
        inserted.muter_hub_user_did::text, inserted.muter_hub_user_did,
        'hub-api', sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1)
    FROM inserted
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM inserted)::bigint AS inserted_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows;

-- name: DeleteHubUserMute :one
WITH deleted AS (
    DELETE FROM vetchium.hub_user_mutes AS r
    WHERE r.muter_hub_user_did = sqlc.arg(muter_hub_user_did)
      AND r.muted_hub_user_did = sqlc.arg(muted_hub_user_did)
    RETURNING r.muter_hub_user_did, r.muted_hub_user_did
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.mute.deleted', 'hub_user_mute',
        deleted.muted_hub_user_did::text, 'hub_user',
        deleted.muter_hub_user_did::text, deleted.muter_hub_user_did,
        'hub-api', sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1)
    FROM deleted
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM deleted)::bigint AS deleted_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows;

-- name: ListHubUserMutes :many
SELECT r.muted_hub_user_did, r.muted_handle, r.muted_country_shard_id,
    r.created_at
FROM vetchium.hub_user_mutes AS r
WHERE r.muter_hub_user_did = sqlc.arg(muter_hub_user_did)
  AND (
        sqlc.narg(before_created_at)::timestamptz IS NULL
        OR (r.created_at, r.muted_hub_user_did) < (
            sqlc.narg(before_created_at)::timestamptz,
            sqlc.narg(before_muted_hub_user_did)::uuid
        )
    )
ORDER BY r.created_at DESC, r.muted_hub_user_did DESC
LIMIT sqlc.arg(page_limit);

-- name: HubUserMuteExists :one
SELECT EXISTS (
    SELECT 1 FROM vetchium.hub_user_mutes AS r
    WHERE r.muter_hub_user_did = sqlc.arg(muter_hub_user_did)
      AND r.muted_hub_user_did = sqlc.arg(muted_hub_user_did)
) AS mute_exists;

-- name: HubUserMutedAny :many
SELECT r.muted_hub_user_did
FROM vetchium.hub_user_mutes AS r
WHERE r.muter_hub_user_did = sqlc.arg(muter_hub_user_did)
  AND r.muted_hub_user_did = ANY(sqlc.arg(candidate_dids)::uuid[]);

-- The blocks among the given blockers and blocked users, for embed reads
-- (PST-QTE-009). The caller matches the pairs it asked about.
-- name: HubUserBlockPairs :many
SELECT r.local_hub_user_did AS blocker_hub_user_did,
    r.remote_hub_user_did AS blocked_hub_user_did
FROM vetchium.hub_relationships AS r
WHERE r.local_hub_user_did = ANY(sqlc.arg(blocker_dids)::uuid[])
  AND r.is_blocked
  AND r.remote_hub_user_did = ANY(sqlc.arg(blocked_dids)::uuid[]);

-- Finds a blocked user by the permanent handle the block stored, so an unblock
-- needs no directory (PST-BLK-006).
-- name: GetHubUserBlockByHandle :one
SELECT r.remote_hub_user_did AS blocked_hub_user_did
FROM vetchium.hub_relationships AS r
WHERE r.local_hub_user_did = sqlc.arg(blocker_hub_user_did)
  AND r.is_blocked
  AND r.remote_handle = sqlc.arg(blocked_handle);

-- name: GetHubUserMuteByHandle :one
SELECT r.muted_hub_user_did
FROM vetchium.hub_user_mutes AS r
WHERE r.muter_hub_user_did = sqlc.arg(muter_hub_user_did)
  AND r.muted_handle = sqlc.arg(muted_handle);
