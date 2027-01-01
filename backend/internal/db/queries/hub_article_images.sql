-- Article images (ART-IMG-001 to ART-IMG-007). An image belongs to its author;
-- the lifecycle of its bytes is the profile picture's
-- (agent-guides/object-storage.md).

-- Stages an upload (ART-IMG-006). The statement counts the author's unused
-- and staged images and inserts only below cap_limit (ART-LIM-001), with no
-- lock. Zero inserted rows means the limit is reached (limit_reached) or the
-- user is not active or not entitled (plan_entitled).
-- name: StageHubArticleImage :one
WITH unused AS (
    SELECT count(*)::bigint AS images
    FROM vetchium.hub_article_image_objects AS o
    WHERE o.hub_user_did = sqlc.arg(hub_user_did)
      AND (o.state = 'uploading' OR o.unreferenced_at IS NOT NULL)
), inserted AS (
    INSERT INTO vetchium.hub_article_image_objects (
        object_id, hub_user_did, format, byte_size, width, height,
        content_sha256, upload_expires_at
    )
    SELECT sqlc.arg(object_id), u.hub_user_did, sqlc.arg(format),
        sqlc.arg(byte_size), sqlc.arg(width), sqlc.arg(height),
        sqlc.arg(content_sha256), now() + interval '15 minutes'
    FROM vetchium.hub_users AS u
    WHERE u.hub_user_did = sqlc.arg(hub_user_did)
      AND u.hub_user_state = 'active'
      AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
      AND (SELECT unused.images FROM unused) < sqlc.arg(cap_limit)::bigint
    RETURNING object_id, hub_user_did, format, byte_size, width, height
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article-image.upload-prepared',
        'hub_article_image', i.object_id::text, 'hub_user',
        i.hub_user_did::text, i.hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1, 'format', i.format,
            'byte_size', i.byte_size, 'width', i.width, 'height', i.height)
    FROM inserted AS i
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM inserted)::bigint AS inserted_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows,
    ((SELECT unused.images FROM unused)
        >= sqlc.arg(cap_limit)::bigint)::boolean AS limit_reached,
    EXISTS (
        SELECT 1 FROM vetchium.hub_users AS a
        WHERE a.hub_user_did = sqlc.arg(hub_user_did)
          AND a.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
    )::boolean AS plan_entitled;

-- The staged or stored image of a retried upload, locked.
-- name: GetHubArticleImageUpload :one
SELECT o.state, o.content_sha256, o.upload_expires_at, o.width, o.height,
    (u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[]))::boolean
        AS plan_entitled
FROM vetchium.hub_article_image_objects AS o
JOIN vetchium.hub_users AS u ON u.hub_user_did = o.hub_user_did
WHERE o.object_id = sqlc.arg(object_id)
  AND o.hub_user_did = sqlc.arg(hub_user_did)
FOR NO KEY UPDATE OF o;

-- The bytes are stored. The image starts unused (ART-IMG-003).
-- name: ActivateHubArticleImage :one
WITH activated AS (
    UPDATE vetchium.hub_article_image_objects AS o
    SET state = 'active', upload_expires_at = NULL, unreferenced_at = now()
    WHERE o.object_id = sqlc.arg(object_id)
      AND o.hub_user_did = sqlc.arg(hub_user_did)
      AND o.state = 'uploading'
      AND o.upload_expires_at > now()
      AND EXISTS (
          SELECT 1 FROM vetchium.hub_users AS u
          WHERE u.hub_user_did = o.hub_user_did
            AND u.hub_user_state = 'active'
            AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
      )
    RETURNING o.object_id, o.hub_user_did, o.width, o.height
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article-image.activated',
        'hub_article_image', a.object_id::text, 'hub_user',
        a.hub_user_did::text, a.hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1)
    FROM activated AS a
    RETURNING audit_event_id
)
SELECT activated.object_id, activated.width, activated.height,
    (SELECT count(*) FROM audit)::bigint AS audit_rows
FROM activated;

-- The author's stored images among object_ids, for signed URLs (ART-IMG-007).
-- name: ListActiveHubArticleImages :many
SELECT o.object_id, o.width, o.height
FROM vetchium.hub_article_image_objects AS o
WHERE o.hub_user_did = sqlc.arg(hub_user_did)
  AND o.object_id = ANY(sqlc.arg(object_ids)::uuid[])
  AND o.state = 'active';

-- An abandoned upload expires into the deletion queue.
-- name: QueueExpiredHubArticleImageUploads :one
WITH expired AS (
    UPDATE vetchium.hub_article_image_objects AS o
    SET state = 'pending_delete', upload_expires_at = NULL,
        delete_requested_at = now(),
        next_attempt_at = now() + interval '1 minute'
    WHERE o.state = 'uploading' AND o.upload_expires_at <= now()
      AND o.country_shard_id = sqlc.arg(country_shard_id)
    RETURNING o.object_id, o.hub_user_did
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article-image.upload-expired',
        'hub_article_image', e.object_id::text, 'worker', NULL,
        e.hub_user_did, 'workers', jsonb_build_object('schema_version', 1)
    FROM expired AS e
    RETURNING audit_event_id
)
SELECT count(*)::integer AS expired_count FROM expired;

-- Queues at most `batch` images that no reference has held for an hour
-- (ART-IMG-004). An image that a write has locked is left to a later run, and
-- a row that a write referenced meanwhile no longer matches.
-- name: QueueUnusedHubArticleImages :one
WITH candidates AS MATERIALIZED (
    SELECT o.object_id
    FROM vetchium.hub_article_image_objects AS o
    WHERE o.unreferenced_at <= now() - interval '1 hour'
      AND o.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY o.unreferenced_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
), queued AS (
    UPDATE vetchium.hub_article_image_objects AS o
    SET state = 'pending_delete', unreferenced_at = NULL,
        delete_requested_at = now(),
        next_attempt_at = now() + interval '1 minute'
    FROM candidates
    WHERE o.object_id = candidates.object_id
    RETURNING o.object_id, o.hub_user_did
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article-image.unused-queued',
        'hub_article_image', q.object_id::text, 'worker', NULL,
        q.hub_user_did, 'workers', jsonb_build_object('schema_version', 1)
    FROM queued AS q
    RETURNING audit_event_id
)
SELECT count(*)::integer AS queued_count FROM queued;

-- name: ClaimHubArticleImageDeletion :one
WITH candidate AS (
    SELECT o.object_id
    FROM vetchium.hub_article_image_objects AS o
    WHERE o.state = 'pending_delete'
      AND o.next_attempt_at <= now()
      AND (o.leased_until IS NULL OR o.leased_until <= now())
      AND o.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY o.next_attempt_at, o.created_at, o.object_id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
), claimed AS (
    UPDATE vetchium.hub_article_image_objects AS o
    SET lease_token = sqlc.arg(lease_token),
        leased_until = now() + interval '1 minute',
        attempt_count = o.attempt_count + 1
    WHERE o.object_id = (SELECT candidate.object_id FROM candidate)
    RETURNING o.object_id, o.hub_user_did, o.attempt_count
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article-image.deletion-claimed',
        'hub_article_image', c.object_id::text, 'worker', NULL,
        c.hub_user_did, 'workers',
        jsonb_build_object('schema_version', 1, 'attempt', c.attempt_count)
    FROM claimed AS c
    RETURNING audit_event_id
)
SELECT object_id, hub_user_did, attempt_count FROM claimed;

-- name: RetryHubArticleImageDeletion :execrows
WITH retried AS (
    UPDATE vetchium.hub_article_image_objects AS o
    SET lease_token = NULL, leased_until = NULL,
        next_attempt_at = now() + LEAST(
            interval '5 minutes',
            interval '1 second' * power(2, LEAST(o.attempt_count, 8))
        ),
        last_error = left(sqlc.arg(last_error), 200)
    WHERE o.object_id = sqlc.arg(object_id)
      AND o.state = 'pending_delete'
      AND o.lease_token = sqlc.arg(lease_token)
    RETURNING o.object_id, o.hub_user_did, o.attempt_count
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article-image.deletion-retry-scheduled',
        'hub_article_image', r.object_id::text, 'worker', NULL,
        r.hub_user_did, 'workers',
        jsonb_build_object('schema_version', 1, 'attempt', r.attempt_count)
    FROM retried AS r
    RETURNING audit_event_id
)
SELECT retried.object_id FROM retried;

-- name: CompleteHubArticleImageDeletion :one
WITH deleted AS (
    DELETE FROM vetchium.hub_article_image_objects AS o
    WHERE o.object_id = sqlc.arg(object_id)
      AND o.state = 'pending_delete'
      AND o.lease_token = sqlc.arg(lease_token)
    RETURNING o.object_id, o.hub_user_did
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article-image.object-deleted',
        'hub_article_image', d.object_id::text, 'worker', NULL,
        d.hub_user_did, 'workers', jsonb_build_object('schema_version', 1)
    FROM deleted AS d
    RETURNING audit_event_id
)
SELECT object_id FROM deleted;

-- The country_shards with an abandoned upload or an image to queue.
-- name: ListExpiredHubArticleImageShards :many
SELECT o.country_shard_id
FROM vetchium.hub_article_image_objects AS o
WHERE o.state = 'uploading' AND o.upload_expires_at <= now()
UNION
SELECT o.country_shard_id
FROM vetchium.hub_article_image_objects AS o
WHERE o.unreferenced_at <= now() - interval '1 hour';

-- name: ListDueHubArticleImageDeletionShards :many
SELECT DISTINCT o.country_shard_id
FROM vetchium.hub_article_image_objects AS o
WHERE o.state = 'pending_delete'
  AND o.next_attempt_at <= now()
  AND (o.leased_until IS NULL OR o.leased_until <= now());

-- The stored images among object_ids of any author, for the cards of one page
-- (ART-RD-002). The caller keeps only the images of each Article's author.
-- name: ListHubArticleCardImages :many
SELECT o.object_id, o.hub_user_did, o.width, o.height
FROM vetchium.hub_article_image_objects AS o
WHERE o.object_id = ANY(sqlc.arg(object_ids)::uuid[])
  AND o.state = 'active';
