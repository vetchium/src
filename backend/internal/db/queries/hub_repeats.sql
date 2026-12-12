-- Hub Repeats (agent-guides/posts.md, Repeats). The repeater's tenant holds
-- the Repeat as a hub_posts row of kind `repeat`; the original owner's tenant
-- holds one hub_post_repeats row for each live Repeat. A query that always
-- runs beside an audited statement carries no audit CTE; the caller writes the
-- event. A Repeat holds no words.

-- ---------------------------------------------------------------------------
-- Repeater side
-- ---------------------------------------------------------------------------

-- Creates a Repeat (PST-RPT-004). Every tier repeats, so the statement has no
-- plan gate. The caller locks the user (LockHubUserForPosting) and counts
-- first. The partial unique index gates a second live Repeat of one original:
-- zero inserted rows means the user is not active or already repeats it.
-- name: InsertHubRepeatPost :one
WITH inserted AS (
    INSERT INTO vetchium.hub_posts (
        post_id, author_hub_user_did, kind, allow_replies,
        quote_target_type, quote_owner_principal_type, quote_owner_did,
        quote_owner_address, quote_owner_tenant_id, quote_target_id
    )
    SELECT sqlc.arg(post_id), u.hub_user_did, 'repeat', false,
        'timeline_post', 'hub_user', sqlc.arg(quote_owner_did),
        sqlc.arg(quote_owner_address)::text,
        sqlc.arg(quote_owner_tenant_id)::text, sqlc.arg(quote_target_id)::text
    FROM vetchium.hub_users AS u
    WHERE u.hub_user_did = sqlc.arg(author_hub_user_did)
      AND u.hub_user_state = 'active'
    ON CONFLICT (author_hub_user_did, quote_target_id)
        WHERE kind = 'repeat' AND state = 'live'
    DO NOTHING
    RETURNING post_id, author_hub_user_did, kind, version
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.post.repeated', 'hub_post',
        inserted.post_id, 'hub_user', inserted.author_hub_user_did::text,
        inserted.author_hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1, 'kind', inserted.kind)
    FROM inserted
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM inserted)::bigint AS inserted_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows,
    COALESCE((SELECT max(inserted.version) FROM inserted), 0)::bigint
        AS version;

-- The author's live Repeat of one original, for a repeat that answers `200`
-- with the existing ID (PST-RPT-004).
-- name: GetHubLiveRepeat :one
SELECT p.post_id, p.version, p.created_at
FROM vetchium.hub_posts AS p
WHERE p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.quote_target_id = sqlc.arg(quote_target_id)::text
  AND p.kind = 'repeat'
  AND p.state = 'live';

-- Removes the author's live Repeat of one original (PST-RPT-005) and returns
-- what hub-post-unrepeated needs. Zero rows means no live Repeat.
-- name: RemoveHubRepeat :one
WITH target AS (
    SELECT p.post_id
    FROM vetchium.hub_posts AS p
    WHERE p.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND p.quote_target_id = sqlc.arg(quote_target_id)::text
      AND p.kind = 'repeat'
      AND p.state = 'live'
    FOR UPDATE
), removed AS (
    UPDATE vetchium.hub_posts AS p
    SET state = 'removed', removed_at = now(), version = p.version + 1
    FROM target
    WHERE p.post_id = target.post_id
    RETURNING p.post_id, p.author_hub_user_did, p.version, p.quote_owner_did,
        p.quote_owner_tenant_id, p.quote_target_id
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.post.unrepeated', 'hub_post',
        removed.post_id, 'hub_user', removed.author_hub_user_did::text,
        removed.author_hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1)
    FROM removed
    RETURNING audit_event_id
)
SELECT removed.post_id, removed.version, removed.quote_owner_did,
    removed.quote_owner_tenant_id, removed.quote_target_id,
    (SELECT count(*) FROM audit)::bigint AS audit_rows
FROM removed;

-- The originals among target_ids that the author repeats now, for
-- `viewer_repeated` (PST-RPT-008).
-- name: ListHubLiveRepeatTargets :many
SELECT p.quote_target_id::text AS target_id
FROM vetchium.hub_posts AS p
WHERE p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.kind = 'repeat'
  AND p.state = 'live'
  AND p.quote_target_id = ANY(sqlc.arg(target_ids)::text[]);

-- ---------------------------------------------------------------------------
-- Original owner side
-- ---------------------------------------------------------------------------

-- A redelivered event inserts nothing; zero rows tells the caller to skip the
-- count change (PST-RPT-007).
-- name: InsertHubPostRepeat :execrows
INSERT INTO vetchium.hub_post_repeats (
    target_post_id, repeater_hub_user_did, repeater_handle,
    repeater_tenant_id, repeat_post_id
)
VALUES (
    sqlc.arg(target_post_id), sqlc.arg(repeater_hub_user_did),
    sqlc.arg(repeater_handle), sqlc.arg(repeater_tenant_id),
    sqlc.arg(repeat_post_id)
)
ON CONFLICT (target_post_id, repeat_post_id) DO NOTHING;

-- Zero rows means the Repeat was never recorded, so the caller reduces no
-- count.
-- name: DeleteHubPostRepeat :execrows
DELETE FROM vetchium.hub_post_repeats AS r
WHERE r.target_post_id = sqlc.arg(target_post_id)
  AND r.repeat_post_id = sqlc.arg(repeat_post_id);

-- name: GetHubPostRepeat :one
SELECT r.repeater_hub_user_did
FROM vetchium.hub_post_repeats AS r
WHERE r.target_post_id = sqlc.arg(target_post_id)
  AND r.repeat_post_id = sqlc.arg(repeat_post_id);

-- name: IncrementHubPostRepeatCount :execrows
UPDATE vetchium.hub_posts AS p
SET repeat_count = p.repeat_count + 1
WHERE p.post_id = sqlc.arg(post_id);

-- name: DecrementHubPostRepeatCount :execrows
UPDATE vetchium.hub_posts AS p
SET repeat_count = GREATEST(p.repeat_count - 1, 0)
WHERE p.post_id = sqlc.arg(post_id);

-- Deletes one batch of a removed post's Repeat rows (PST-RPL-013).
-- name: DeleteHubPostRepeatsForCleanup :execrows
WITH doomed AS (
    SELECT r.target_post_id, r.repeat_post_id
    FROM vetchium.hub_post_repeats AS r
    WHERE r.target_post_id = sqlc.arg(target_post_id)
    ORDER BY r.repeat_post_id
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE
)
DELETE FROM vetchium.hub_post_repeats AS r
USING doomed
WHERE r.target_post_id = doomed.target_post_id
  AND r.repeat_post_id = doomed.repeat_post_id;

-- ---------------------------------------------------------------------------
-- Reader side
-- ---------------------------------------------------------------------------

-- The users among dids whom the reader muted or blocked, or who blocked the
-- reader (PST-RPT-010, PST-RPT-013). The reader's copy holds the owner's
-- block as blocked_by_remote.
-- name: ListHubMutedOrBlockedAmong :many
SELECT m.muted_hub_user_did::uuid AS hub_user_did
FROM vetchium.hub_user_mutes AS m
WHERE m.muter_hub_user_did = sqlc.arg(reader_hub_user_did)
  AND m.muted_hub_user_did = ANY(sqlc.arg(dids)::uuid[])
UNION
SELECT r.remote_hub_user_did
FROM vetchium.hub_relationships AS r
WHERE r.local_hub_user_did = sqlc.arg(reader_hub_user_did)
  AND r.is_blocked
  AND r.remote_hub_user_did = ANY(sqlc.arg(dids)::uuid[])
UNION
SELECT c.remote_hub_user_did
FROM vetchium.hub_relationship_copies AS c
WHERE c.local_hub_user_did = sqlc.arg(reader_hub_user_did)
  AND c.blocked_by_remote
  AND c.remote_hub_user_did = ANY(sqlc.arg(dids)::uuid[]);
