-- Hub Repeats (agent-guides/posts.md, Repeats). The repeater's tenant holds
-- the Repeat as a hub_posts row of kind `repeat`; the original owner's tenant
-- holds one hub_post_repeats row for each live Repeat. A query that always
-- runs beside an audited statement carries no audit CTE; the caller writes the
-- event. A Repeat holds no words.

-- ---------------------------------------------------------------------------
-- Repeater side
-- ---------------------------------------------------------------------------

-- Creates a Repeat (PST-RPT-004) and its pending fan-out row. Every tier
-- repeats, so the statement has no plan gate. It counts the author's posts
-- since `since` and inserts only below cap_limit, with no lock
-- (PST-POS-003). The partial unique index gates a second live Repeat of one
-- original. Zero inserted rows means the cap is reached (cap_reached), the
-- user is not active, or the user already repeats it; the caller reads the
-- live Repeat to tell.
-- name: InsertHubRepeatPost :one
WITH recent AS (
    SELECT count(*)::bigint AS posts
    FROM vetchium.hub_posts AS r
    WHERE r.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND r.created_at > sqlc.arg(since)::timestamptz
), inserted AS (
    INSERT INTO vetchium.hub_posts (
        post_id, author_hub_user_did, kind, allow_replies,
        quote_target_type, quote_owner_principal_type, quote_owner_did,
        quote_owner_address, quote_owner_country_shard_id, quote_target_id
    )
    SELECT sqlc.arg(post_id), u.hub_user_did, 'repeat', false,
        'timeline_post', 'hub_user', sqlc.arg(quote_owner_did),
        sqlc.arg(quote_owner_address)::text,
        sqlc.arg(quote_owner_country_shard_id)::integer,
        sqlc.arg(quote_target_id)::text
    FROM vetchium.hub_users AS u
    WHERE u.hub_user_did = sqlc.arg(author_hub_user_did)
      AND u.hub_user_state = 'active'
      AND (SELECT recent.posts FROM recent) < sqlc.arg(cap_limit)::bigint
    ON CONFLICT (author_hub_user_did, quote_target_id)
        WHERE kind = 'repeat' AND state = 'live'
    DO NOTHING
    RETURNING post_id, author_hub_user_did, kind, version, created_at
), fanout AS (
    INSERT INTO vetchium.hub_post_fanouts (post_id, created_at)
    SELECT inserted.post_id, inserted.created_at FROM inserted
    RETURNING post_id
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
    (SELECT count(*) FROM fanout)::bigint AS fanout_rows,
    COALESCE((SELECT max(inserted.version) FROM inserted), 0)::bigint
        AS version,
    ((SELECT recent.posts FROM recent) >= sqlc.arg(cap_limit)::bigint)::boolean
        AS cap_reached;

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
    FOR NO KEY UPDATE
), removed AS (
    UPDATE vetchium.hub_posts AS p
    SET state = 'removed', removed_at = now(), version = p.version + 1
    FROM target
    WHERE p.post_id = target.post_id
    RETURNING p.post_id, p.author_hub_user_did, p.version, p.quote_owner_did,
        p.quote_owner_country_shard_id, p.quote_target_id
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
    removed.quote_owner_country_shard_id, removed.quote_target_id,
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

-- A redelivered event inserts nothing, and neither does one whose original is
-- not live at the insert (a removal can commit after the receiver's read, and
-- cleanup waits longer than the statement timeout, PST-RPL-013); zero rows
-- tells the caller to skip the count change (PST-RPT-007).
-- name: InsertHubPostRepeat :execrows
INSERT INTO vetchium.hub_post_repeats (
    target_post_id, repeater_hub_user_did, repeater_handle,
    repeater_country_shard_id, repeat_post_id
)
SELECT sqlc.arg(target_post_id)::text, sqlc.arg(repeater_hub_user_did)::uuid,
    sqlc.arg(repeater_handle)::text,
    sqlc.arg(repeater_country_shard_id)::integer,
    sqlc.arg(repeat_post_id)::text
WHERE EXISTS (
    SELECT 1 FROM vetchium.hub_posts AS p
    WHERE p.post_id = sqlc.arg(target_post_id) AND p.state = 'live'
)
ON CONFLICT (target_post_id, repeat_post_id, country_shard_id) DO NOTHING;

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

-- Records one change to a post's Repeat count, applied by the count job
-- (PST-RPT-007).
-- name: InsertHubPostRepeatDelta :exec
INSERT INTO vetchium.hub_post_count_deltas (post_id, repeat_delta)
VALUES (sqlc.arg(post_id), sqlc.arg(delta)::integer);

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
