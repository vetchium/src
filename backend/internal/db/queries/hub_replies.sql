-- Hub post replies (agent-guides/posts.md, Replies). The reply author's tenant
-- holds the words (hub_reply_texts); the post owner's tenant holds the
-- structure and the reply copy (hub_post_replies). A query that always runs
-- beside an audited statement (a federation hook, a handler, a worker job)
-- carries no audit CTE; the caller writes the event. The audit never holds
-- words.

-- Writes one audit event for a statement that carries no audit CTE. The
-- payload never holds words.
-- name: InsertHubPostAuditEvent :exec
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, actor_id,
    subject_hub_user_did, source, idempotency_key, payload
)
VALUES (
    sqlc.arg(tenant_id), sqlc.arg(action)::text, sqlc.arg(entity_type)::text,
    sqlc.arg(entity_id)::text, sqlc.arg(actor_type)::text,
    sqlc.arg(actor_id)::text, sqlc.arg(subject_hub_user_did), sqlc.arg(source)::text,
    sqlc.narg(idempotency_key)::text, sqlc.arg(payload)::jsonb
);

-- ---------------------------------------------------------------------------
-- Replier side
-- ---------------------------------------------------------------------------

-- Stores the pending reply text. The statement counts the author's replies
-- since `since` and inserts only below cap_limit, with no lock: parallel
-- requests of one author can overshoot the cap by the number in flight
-- (PST-RPL-001). Zero rows means the cap is reached.
-- name: InsertPendingHubReplyText :execrows
INSERT INTO vetchium.hub_reply_texts (
    reply_id, author_hub_user_did, post_owner_hub_user_did,
    post_owner_handle, post_owner_country_shard_id, post_id, parent_reply_id,
    parent_author_hub_user_did, reply_to_author_hub_user_did, operation_id,
    body, state
)
SELECT sqlc.arg(reply_id), sqlc.arg(author_hub_user_did),
    sqlc.arg(post_owner_hub_user_did), sqlc.arg(post_owner_handle),
    sqlc.arg(post_owner_country_shard_id), sqlc.arg(post_id),
    sqlc.narg(parent_reply_id), sqlc.narg(parent_author_hub_user_did),
    sqlc.narg(reply_to_author_hub_user_did),
    sqlc.arg(operation_id), sqlc.arg(body), 'pending'
WHERE (
    SELECT count(*)
    FROM vetchium.hub_reply_texts AS r
    WHERE r.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND r.created_at > sqlc.arg(since)::timestamptz
) < sqlc.arg(cap_limit)::bigint;

-- Settles one pending reply (PST-RPL-008). Zero rows means the row is gone or
-- no longer pending.
-- name: SettleHubReplyTextLive :execrows
UPDATE vetchium.hub_reply_texts AS r
SET state = 'live', operation_id = NULL, on_article = sqlc.arg(on_article)
WHERE r.operation_id = sqlc.arg(operation_id)
  AND r.state = 'pending';

-- name: DeletePendingHubReplyText :execrows
DELETE FROM vetchium.hub_reply_texts AS r
WHERE r.operation_id = sqlc.arg(operation_id)
  AND r.state = 'pending';

-- Everything the edit, remove, and Replies tab handlers need to route one
-- reply of this author. window_open uses the database clock, as the edit does.
-- name: GetHubReplyText :one
SELECT r.reply_id, r.post_id, r.parent_reply_id, r.parent_author_hub_user_did,
    r.reply_to_author_hub_user_did, r.post_owner_hub_user_did, r.post_owner_handle, r.post_owner_country_shard_id, r.body, r.state,
    r.revision, r.version, r.created_at, r.edited_at,
    (r.created_at > now() - interval '30 minutes') AS window_open
FROM vetchium.hub_reply_texts AS r
WHERE r.reply_id = sqlc.arg(reply_id)
  AND r.author_hub_user_did = sqlc.arg(author_hub_user_did);

-- Edits a live reply inside its 30-minute window (PST-RPL-010). It keeps the
-- old body as a revision in the same statement. Zero updated rows means a
-- condition failed; GetHubReplyText tells which one.
-- name: EditHubReplyText :one
WITH target AS (
    SELECT r.reply_id, r.author_hub_user_did, r.body, r.revision
    FROM vetchium.hub_reply_texts AS r
    WHERE r.reply_id = sqlc.arg(reply_id)
      AND r.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND r.state = 'live'
      AND r.revision = sqlc.arg(revision)::integer
      AND r.created_at > now() - interval '30 minutes'
    FOR UPDATE
), kept AS (
    INSERT INTO vetchium.hub_reply_revisions (reply_id, revision, body)
    SELECT target.reply_id, target.revision, target.body FROM target
    RETURNING reply_id
), updated AS (
    UPDATE vetchium.hub_reply_texts AS r
    SET body = sqlc.arg(body), revision = r.revision + 1,
        version = r.version + 1, edited_at = now()
    FROM target
    WHERE r.reply_id = target.reply_id
    RETURNING r.reply_id, r.author_hub_user_did, r.revision, r.version
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.reply.edited', 'hub_reply',
        updated.reply_id, 'hub_user', updated.author_hub_user_did::text,
        updated.author_hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1, 'revision', updated.revision)
    FROM updated
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM updated)::bigint AS updated_rows,
    (SELECT count(*) FROM kept)::bigint AS kept_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows,
    COALESCE((SELECT max(updated.revision) FROM updated), 0)::integer
        AS new_revision,
    COALESCE((SELECT max(updated.version) FROM updated), 0)::bigint
        AS new_version;

-- Removal clears the words and the revisions in one statement (PST-RPL-011).
-- A reply on a removed post can go too. was_live tells the caller whether the
-- post owner's tenant still holds a copy to clear.
-- name: RemoveHubReplyText :one
WITH target AS (
    SELECT r.reply_id, r.state AS old_state
    FROM vetchium.hub_reply_texts AS r
    WHERE r.reply_id = sqlc.arg(reply_id)
      AND r.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND r.state IN ('live', 'post_removed', 'hidden')
    FOR UPDATE
), removed AS (
    UPDATE vetchium.hub_reply_texts AS r
    SET state = 'removed', body = NULL, removed_at = now(),
        version = r.version + 1
    FROM target
    WHERE r.reply_id = target.reply_id
    RETURNING r.reply_id, r.author_hub_user_did, r.version
), cleared AS (
    DELETE FROM vetchium.hub_reply_revisions AS v
    USING removed
    WHERE v.reply_id = removed.reply_id
    RETURNING v.reply_id
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.reply.removed', 'hub_reply',
        removed.reply_id, 'hub_user', removed.author_hub_user_did::text,
        removed.author_hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1)
    FROM removed
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM removed)::bigint AS removed_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows,
    COALESCE((SELECT max(removed.version) FROM removed), 0)::bigint
        AS new_version,
    EXISTS (
        SELECT 1 FROM target WHERE target.old_state IN ('live', 'hidden')
    )::boolean AS was_live;

-- The receiver of hub-post-removed (PST-RPL-013). Only pending, live, and
-- hidden replies change; the operation ID goes with the pending state.
-- name: MarkHubRepliesPostRemoved :execrows
UPDATE vetchium.hub_reply_texts AS r
SET state = 'post_removed', operation_id = NULL
WHERE r.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND r.post_owner_hub_user_did = sqlc.arg(post_owner_hub_user_did)
  AND r.post_id = sqlc.arg(post_id)
  AND r.state IN ('pending', 'live', 'hidden');

-- The Replies tab (PST-TAB-001, PST-TAB-003). A post_removed row returns no
-- words. A hidden row is the author's alone (MOD-PST-006).
-- name: ListHubReplyTextsByAuthor :many
SELECT r.reply_id, r.post_id, r.parent_reply_id, r.post_owner_handle,
    r.post_owner_country_shard_id, r.state,
    words.body,
    r.revision, r.version, r.created_at, r.edited_at
FROM vetchium.hub_reply_texts AS r
LEFT JOIN vetchium.hub_reply_texts AS words
    ON words.reply_id = r.reply_id AND words.state IN ('live', 'hidden')
WHERE r.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND r.state IN ('live', 'post_removed', 'hidden')
  AND (r.state <> 'hidden' OR sqlc.arg(include_hidden)::boolean)
  AND (
        sqlc.narg(before_created_at)::timestamptz IS NULL
        OR (r.created_at, r.reply_id) < (
            sqlc.narg(before_created_at)::timestamptz,
            sqlc.narg(before_reply_id)::text COLLATE "C"
        )
    )
ORDER BY r.created_at DESC, r.reply_id DESC
LIMIT sqlc.arg(page_limit);

-- Pending replies whose operation is past expires_at (PST-RPL-009).
-- name: ListExpiredPendingHubReplyTexts :many
SELECT r.reply_id, r.author_hub_user_did, r.operation_id
FROM vetchium.hub_reply_texts AS r
JOIN vetchium.federation_operations AS o ON o.operation_id = r.operation_id
WHERE r.state = 'pending'
  AND o.expires_at < now()
  AND r.country_shard_id = sqlc.arg(country_shard_id)
ORDER BY o.expires_at, r.reply_id
LIMIT sqlc.arg(page_limit);

-- The reaper deletes only rows that are still pending. One audit event for
-- each deleted row; the audit never holds words. It returns the deleted rows,
-- so the caller tells each post owner (PST-RPL-009).
-- name: DeleteHubReplyTextsByIDs :many
WITH deleted AS (
    DELETE FROM vetchium.hub_reply_texts AS r
    WHERE r.reply_id = ANY(sqlc.arg(reply_ids)::text[])
      AND r.state = 'pending'
    RETURNING r.reply_id, r.author_hub_user_did, r.post_owner_hub_user_did,
        r.post_id, r.version
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.reply.pending-reaped', 'hub_reply',
        deleted.reply_id, 'worker', 'workers', deleted.author_hub_user_did,
        'workers', jsonb_build_object('schema_version', 1)
    FROM deleted
    RETURNING audit_event_id
)
SELECT deleted.reply_id, deleted.author_hub_user_did,
    deleted.post_owner_hub_user_did, deleted.post_id, deleted.version,
    (SELECT count(*) FROM audit)::bigint AS audit_rows
FROM deleted
ORDER BY deleted.reply_id;

-- ---------------------------------------------------------------------------
-- Post owner side
-- ---------------------------------------------------------------------------

-- Reads the post for one reply command (PST-RPL-003, PST-RPL-007) with no
-- lock: a reply inserts its structure row and a count delta and updates no
-- shared row, so replies to one post never wait for each other.
-- owner_active is false for a suspended owner, whose post takes no reply
-- (MOD-USR-003). The author events ignore it: their copies stay for a
-- reinstatement.
-- name: GetHubPostForReply :one
SELECT p.post_id, p.author_hub_user_did, p.kind, p.state, p.allow_replies,
    EXISTS (
        SELECT 1 FROM vetchium.hub_users AS u
        WHERE u.hub_user_did = p.author_hub_user_did
          AND u.hub_user_state = 'active'
    )::boolean AS owner_active
FROM vetchium.hub_posts AS p
WHERE p.post_id = sqlc.arg(post_id)
  AND p.kind <> 'repeat';

-- Locks the reply copy for an author event. FOR NO KEY UPDATE, so a sub-reply
-- insert, which takes FOR KEY SHARE on its parent, never waits for it.
-- name: GetHubPostReplyForUpdate :one
SELECT r.post_id, r.reply_id, r.parent_reply_id, r.reply_to_reply_id,
    r.reply_to_handle, r.author_hub_user_did,
    r.author_handle, r.author_country_shard_id, r.body, r.revision, r.state,
    r.hidden_by_moderation, r.child_count, r.child_row_count, r.created_at,
    r.country_shard_id
FROM vetchium.hub_post_replies AS r
WHERE r.post_id = sqlc.arg(post_id)
  AND r.reply_id = sqlc.arg(reply_id)
FOR NO KEY UPDATE;

-- Inserts the reply copy only while the post is live and, for a sub-reply, the
-- parent is live, so a removal that commits after the receiver's reads leaves a
-- race window of this one statement, shorter than the cleanup delay
-- (PST-RPL-013). post_live and parent_live say which check refused; inserted is
-- 0 for a redelivered command, and the caller then skips the count change.
-- name: InsertHubPostReply :one
WITH post AS (
    SELECT 1 FROM vetchium.hub_posts AS p
    WHERE p.post_id = sqlc.arg(post_id)::text
      AND p.state = 'live' AND p.kind <> 'repeat'
      AND EXISTS (
          SELECT 1 FROM vetchium.hub_users AS u
          WHERE u.hub_user_did = p.author_hub_user_did
            AND u.hub_user_state = 'active'
      )
), parent AS (
    SELECT 1 FROM vetchium.hub_post_replies AS r
    WHERE r.post_id = sqlc.arg(post_id)::text
      AND r.reply_id = sqlc.narg(parent_reply_id)::text
      AND r.state = 'live' AND NOT r.hidden_by_moderation
      AND NOT EXISTS (
          SELECT 1 FROM vetchium.hub_suspended_accounts AS s
          WHERE s.hub_user_did = r.author_hub_user_did
            AND s.country_shard_id = r.country_shard_id AND s.suspended
      )
), inserted AS (
    INSERT INTO vetchium.hub_post_replies (
        post_id, reply_id, parent_reply_id, reply_to_reply_id, reply_to_handle,
        author_hub_user_did, author_handle, author_country_shard_id, body
    )
    SELECT sqlc.arg(post_id)::text, sqlc.arg(reply_id)::text,
        sqlc.narg(parent_reply_id)::text, sqlc.narg(reply_to_reply_id)::text,
        sqlc.narg(reply_to_handle)::text, sqlc.arg(author_hub_user_did)::uuid,
        sqlc.arg(author_handle)::text,
        sqlc.arg(author_country_shard_id)::integer,
        sqlc.narg(body)::text
    WHERE EXISTS (SELECT 1 FROM post)
      AND (sqlc.narg(parent_reply_id)::text IS NULL
           OR EXISTS (SELECT 1 FROM parent))
    ON CONFLICT (post_id, reply_id, country_shard_id) DO NOTHING
    RETURNING 1
)
SELECT EXISTS (SELECT 1 FROM post) AS post_live,
    COALESCE(sqlc.narg(parent_reply_id)::text IS NULL
        OR EXISTS (SELECT 1 FROM parent), false)::boolean AS parent_live,
    (SELECT count(*) FROM inserted)::bigint AS inserted;

-- Records one change to the counts (PST-RPL-014): the caller passes the
-- deltas, and the count job applies them. The child row count only goes up,
-- so only a registered sub-reply passes a child_row_delta.
-- name: InsertHubPostReplyDelta :exec
INSERT INTO vetchium.hub_post_count_deltas (
    post_id, parent_reply_id, reply_delta, child_delta, child_row_delta
)
VALUES (
    sqlc.arg(post_id), sqlc.narg(parent_reply_id), sqlc.arg(reply_delta)::integer,
    sqlc.arg(child_delta)::integer, sqlc.arg(child_row_delta)::integer
);

-- The owner hides or unhides a reply (PST-RPL-012). It returns the old and the
-- new state so the caller applies the count rule. A repeat writes no row, so
-- the transaction needs no audit event. Zero rows means the reply is missing
-- or not live or hidden.
-- name: SetHubPostReplyState :one
WITH target AS (
    SELECT r.post_id, r.reply_id, r.state AS old_state, r.parent_reply_id
    FROM vetchium.hub_post_replies AS r
    WHERE r.post_id = sqlc.arg(post_id)
      AND r.reply_id = sqlc.arg(reply_id)
      AND r.state IN ('live', 'hidden_by_owner')
      -- The owner cannot change a reply an administrator hid (MOD-PST-005).
      AND NOT r.hidden_by_moderation
    FOR NO KEY UPDATE
),
changed AS (
    UPDATE vetchium.hub_post_replies AS r
    SET state = sqlc.arg(new_state)::vetchium.hub_post_reply_state
    FROM target
    WHERE r.post_id = target.post_id
      AND r.reply_id = target.reply_id
      AND r.state <> sqlc.arg(new_state)::vetchium.hub_post_reply_state
      AND sqlc.arg(new_state)::vetchium.hub_post_reply_state
          IN ('live', 'hidden_by_owner')
)
SELECT target.old_state,
    sqlc.arg(new_state)::vetchium.hub_post_reply_state AS new_state,
    target.parent_reply_id
FROM target
WHERE sqlc.arg(new_state)::vetchium.hub_post_reply_state
      IN ('live', 'hidden_by_owner');

-- The reply author edited the reply (PST-RPL-010). A removed copy stays
-- removed.
-- name: UpdateHubPostReplyCopy :execrows
UPDATE vetchium.hub_post_replies AS r
SET body = sqlc.arg(body), revision = sqlc.arg(revision)::integer
WHERE r.post_id = sqlc.arg(post_id)
  AND r.reply_id = sqlc.arg(reply_id)
  AND r.state IN ('live', 'hidden_by_owner')
  AND r.revision < sqlc.arg(revision)::integer;

-- An administrator hid or restored the reply (MOD-PST-004). The copy stays.
-- Zero rows means it already is so.
-- name: SetHubPostReplyModeration :execrows
UPDATE vetchium.hub_post_replies AS r
SET hidden_by_moderation = sqlc.arg(hidden)
WHERE r.post_id = sqlc.arg(post_id)
  AND r.reply_id = sqlc.arg(reply_id)
  AND r.state <> 'author_removed'
  AND r.hidden_by_moderation <> sqlc.arg(hidden);

-- The reply author removed the reply (PST-OWN-002). It returns the old state
-- for the count rule; zero rows means the copy is already cleared or missing.
-- name: ClearHubPostReplyCopy :one
WITH target AS (
    SELECT r.post_id, r.reply_id, r.state AS old_state,
        r.hidden_by_moderation AS was_hidden
    FROM vetchium.hub_post_replies AS r
    WHERE r.post_id = sqlc.arg(post_id)
      AND r.reply_id = sqlc.arg(reply_id)
      AND r.state <> 'author_removed'
    FOR NO KEY UPDATE
)
UPDATE vetchium.hub_post_replies AS r
SET state = 'author_removed', body = NULL, hidden_by_moderation = false
FROM target
WHERE r.post_id = target.post_id
  AND r.reply_id = target.reply_id
RETURNING target.old_state, target.was_hidden, r.parent_reply_id;

-- One page of a thread (PST-THR-002): top-level replies when parent_reply_id
-- is NULL, else the sub-replies of that reply. The page starts after the
-- `after` position, or at the `from` position (PST-THR-009). The caller asks
-- for one row more than the page size. author_suspended marks a reply that
-- shows as PST-THR-004 says to everyone (MOD-USR-004).
-- name: ListHubPostReplies :many
SELECT r.reply_id, r.parent_reply_id, r.reply_to_handle,
    r.author_hub_user_did, r.author_handle,
    r.author_country_shard_id, r.body, r.revision, r.state, r.child_count,
    r.child_row_count, r.created_at, r.hidden_by_moderation,
    EXISTS (
        SELECT 1 FROM vetchium.hub_suspended_accounts AS s
        WHERE s.hub_user_did = r.author_hub_user_did
          AND s.country_shard_id = r.country_shard_id AND s.suspended
    )::boolean AS author_suspended
FROM vetchium.hub_post_replies AS r
WHERE r.post_id = sqlc.arg(post_id)
  AND (
        (sqlc.narg(parent_reply_id)::text IS NULL AND r.parent_reply_id IS NULL)
        OR r.parent_reply_id = sqlc.narg(parent_reply_id)::text
    )
  AND (
        sqlc.narg(after_created_at)::timestamptz IS NULL
        OR (r.created_at, r.reply_id) > (
            sqlc.narg(after_created_at)::timestamptz,
            sqlc.narg(after_reply_id)::text COLLATE "C"
        )
    )
  AND (
        sqlc.narg(from_created_at)::timestamptz IS NULL
        OR (r.created_at, r.reply_id) >= (
            sqlc.narg(from_created_at)::timestamptz,
            sqlc.narg(from_reply_id)::text COLLATE "C"
        )
    )
ORDER BY r.created_at ASC, r.reply_id ASC
LIMIT sqlc.arg(page_limit);

-- The same list newest first (PST-THR-011). The page starts after the `after`
-- position. Returns the columns of ListHubPostReplies.
-- name: ListHubPostRepliesNewestFirst :many
SELECT r.reply_id, r.parent_reply_id, r.reply_to_handle,
    r.author_hub_user_did, r.author_handle,
    r.author_country_shard_id, r.body, r.revision, r.state, r.child_count,
    r.child_row_count, r.created_at, r.hidden_by_moderation,
    EXISTS (
        SELECT 1 FROM vetchium.hub_suspended_accounts AS s
        WHERE s.hub_user_did = r.author_hub_user_did
          AND s.country_shard_id = r.country_shard_id AND s.suspended
    )::boolean AS author_suspended
FROM vetchium.hub_post_replies AS r
WHERE r.post_id = sqlc.arg(post_id)
  AND (
        (sqlc.narg(parent_reply_id)::text IS NULL AND r.parent_reply_id IS NULL)
        OR r.parent_reply_id = sqlc.narg(parent_reply_id)::text
    )
  AND (
        sqlc.narg(after_created_at)::timestamptz IS NULL
        OR (r.created_at, r.reply_id) < (
            sqlc.narg(after_created_at)::timestamptz,
            sqlc.narg(after_reply_id)::text COLLATE "C"
        )
    )
ORDER BY r.created_at DESC, r.reply_id DESC
LIMIT sqlc.arg(page_limit);

-- The first sub-replies of every top-level reply of one page, in one
-- statement (PST-THR-013). Only rows the viewer may see count toward the
-- limit: live rows, and hidden rows for their author and the post owner. A
-- sub-reply has no sub-replies, so a row that is not shown is left out
-- (PST-THR-004). Returns the columns of ListHubPostReplies.
-- name: ListHubPostSubReplies :many
SELECT s.reply_id, s.parent_reply_id, s.reply_to_handle,
    s.author_hub_user_did, s.author_handle, s.author_country_shard_id, s.body,
    s.revision, s.state, s.child_count, s.child_row_count, s.created_at,
    s.hidden_by_moderation, false::boolean AS author_suspended
FROM unnest(sqlc.arg(parent_reply_ids)::text[]) AS p(id)
CROSS JOIN LATERAL (
    -- One bounded read of hub_post_replies_children_idx per parent.
    SELECT r.reply_id, r.parent_reply_id, r.reply_to_handle,
        r.author_hub_user_did, r.author_handle, r.author_country_shard_id,
        r.body,
        r.revision, r.state, r.child_count, r.child_row_count, r.created_at,
        r.hidden_by_moderation
    FROM vetchium.hub_post_replies AS r
    WHERE r.post_id = sqlc.arg(post_id)
      AND r.parent_reply_id = p.id
      -- A reply an administrator hid is its author's alone (MOD-PST-005).
      AND (
            NOT r.hidden_by_moderation
            OR r.author_hub_user_did = sqlc.arg(viewer_hub_user_did)
        )
      AND (
            r.state = 'live'
            OR (
                r.state = 'hidden_by_owner'
                AND (
                    r.author_hub_user_did = sqlc.arg(viewer_hub_user_did)
                    OR sqlc.arg(owner_hub_user_did)::uuid
                        = sqlc.arg(viewer_hub_user_did)::uuid
                )
            )
        )
      AND NOT EXISTS (
          SELECT 1 FROM vetchium.hub_suspended_accounts AS a
          WHERE a.hub_user_did = r.author_hub_user_did
            AND a.country_shard_id = r.country_shard_id AND a.suspended
      )
    ORDER BY r.created_at ASC, r.reply_id ASC
    LIMIT sqlc.arg(per_parent)::integer
) AS s
ORDER BY s.parent_reply_id, s.created_at ASC, s.reply_id ASC;

-- The newest sub-replies of every top-level reply of one page, newest first,
-- in one statement (PST-THR-013, with newest_first). Only rows the viewer
-- may see count toward the limit: live rows, and hidden rows for their author
-- and the post owner. A sub-reply has no sub-replies, so a row that is not
-- shown is left out (PST-THR-004). Returns the columns of ListHubPostReplies.
-- name: ListHubPostNewestSubReplies :many
SELECT s.reply_id, s.parent_reply_id, s.reply_to_handle,
    s.author_hub_user_did, s.author_handle, s.author_country_shard_id, s.body,
    s.revision, s.state, s.child_count, s.child_row_count, s.created_at,
    s.hidden_by_moderation, false::boolean AS author_suspended
FROM unnest(sqlc.arg(parent_reply_ids)::text[]) AS p(id)
CROSS JOIN LATERAL (
    -- One bounded read of hub_post_replies_children_idx per parent.
    SELECT r.reply_id, r.parent_reply_id, r.reply_to_handle,
        r.author_hub_user_did, r.author_handle, r.author_country_shard_id,
        r.body,
        r.revision, r.state, r.child_count, r.child_row_count, r.created_at,
        r.hidden_by_moderation
    FROM vetchium.hub_post_replies AS r
    WHERE r.post_id = sqlc.arg(post_id)
      AND r.parent_reply_id = p.id
      -- A reply an administrator hid is its author's alone (MOD-PST-005).
      AND (
            NOT r.hidden_by_moderation
            OR r.author_hub_user_did = sqlc.arg(viewer_hub_user_did)
        )
      AND (
            r.state = 'live'
            OR (
                r.state = 'hidden_by_owner'
                AND (
                    r.author_hub_user_did = sqlc.arg(viewer_hub_user_did)
                    OR sqlc.arg(owner_hub_user_did)::uuid
                        = sqlc.arg(viewer_hub_user_did)::uuid
                )
            )
        )
      AND NOT EXISTS (
          SELECT 1 FROM vetchium.hub_suspended_accounts AS a
          WHERE a.hub_user_did = r.author_hub_user_did
            AND a.country_shard_id = r.country_shard_id AND a.suspended
      )
    ORDER BY r.created_at DESC, r.reply_id DESC
    LIMIT sqlc.arg(per_parent)::integer
) AS s
ORDER BY s.parent_reply_id, s.created_at DESC, s.reply_id DESC;

-- name: GetHubPostReply :one
SELECT r.reply_id, r.parent_reply_id, r.author_hub_user_did, r.author_handle,
    r.author_country_shard_id, r.body, r.revision, r.state, r.child_count,
    r.child_row_count, r.created_at, r.hidden_by_moderation,
    EXISTS (
        SELECT 1 FROM vetchium.hub_suspended_accounts AS s
        WHERE s.hub_user_did = r.author_hub_user_did
          AND s.country_shard_id = r.country_shard_id AND s.suspended
    )::boolean AS author_suspended
FROM vetchium.hub_post_replies AS r
WHERE r.post_id = sqlc.arg(post_id)
  AND r.reply_id = sqlc.arg(reply_id);

-- ---------------------------------------------------------------------------
-- Post cleanup (PST-RPL-013)
-- ---------------------------------------------------------------------------

-- Starts one minute after removal, longer than the 30 s statement_timeout: the
-- receivers insert only while the post is live, in the one statement that
-- inserts, so that statement has committed or aborted by then (PST-RPL-013).
-- name: ListRemovedHubPostsForCleanup :many
SELECT p.post_id, p.author_hub_user_did, p.version, p.cleanup_author_cursor,
    p.country_shard_id
FROM vetchium.hub_posts AS p
WHERE p.state IN ('removed', 'taken_down')
  AND p.cleanup_done_at IS NULL
  AND (p.removed_at IS NULL OR p.removed_at < now() - interval '1 minute')
  AND p.country_shard_id = sqlc.arg(country_shard_id)
ORDER BY p.removed_at NULLS LAST, p.post_id
LIMIT sqlc.arg(page_limit);

-- Locks the post for one cleanup commit, so two workers never enqueue the same
-- page.
-- name: GetHubPostForCleanup :one
SELECT p.post_id, p.author_hub_user_did, p.state, p.version,
    p.cleanup_author_cursor, p.cleanup_done_at
FROM vetchium.hub_posts AS p
WHERE p.post_id = sqlc.arg(post_id)
FOR NO KEY UPDATE;

-- One page of distinct reply authors, ordered by DID. Authors whose replies
-- are all author_removed hold no words to mark and are left out.
-- name: ListHubPostReplyAuthors :many
SELECT DISTINCT ON (r.author_hub_user_did)
    r.author_hub_user_did, r.author_handle, r.author_country_shard_id
FROM vetchium.hub_post_replies AS r
WHERE r.post_id = sqlc.arg(post_id)
  AND r.state <> 'author_removed'
  AND (
        sqlc.narg(after_author_hub_user_did)::uuid IS NULL
        OR r.author_hub_user_did > sqlc.narg(after_author_hub_user_did)::uuid
    )
ORDER BY r.author_hub_user_did, r.created_at DESC
LIMIT sqlc.arg(page_limit);

-- Records the last reply author a cleanup commit enqueued for, so a later run
-- resumes after it.
-- name: SetHubPostCleanupCursor :execrows
UPDATE vetchium.hub_posts AS p
SET cleanup_author_cursor = sqlc.arg(cleanup_author_cursor)
WHERE p.post_id = sqlc.arg(post_id)
  AND p.state IN ('removed', 'taken_down')
  AND p.cleanup_done_at IS NULL;

-- Deletes one batch of the post's structure rows that have no sub-reply row,
-- so a commit stays bounded and a parent goes after its children.
-- name: DeleteHubPostReplyLeaves :execrows
WITH doomed AS (
    SELECT r.post_id, r.reply_id
    FROM vetchium.hub_post_replies AS r
    WHERE r.post_id = sqlc.arg(post_id)
      AND NOT EXISTS (
          SELECT 1
          FROM vetchium.hub_post_replies AS child
          WHERE child.post_id = r.post_id
            AND child.parent_reply_id = r.reply_id
      )
    ORDER BY r.reply_id
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE
)
DELETE FROM vetchium.hub_post_replies AS r
USING doomed
WHERE r.post_id = doomed.post_id
  AND r.reply_id = doomed.reply_id;

-- name: MarkHubPostCleanupDone :execrows
UPDATE vetchium.hub_posts AS p
SET cleanup_done_at = now()
WHERE p.post_id = sqlc.arg(post_id)
  AND p.state IN ('removed', 'taken_down')
  AND p.cleanup_done_at IS NULL;

-- name: ListExpiredPendingHubReplyShards :many
SELECT DISTINCT r.country_shard_id
FROM vetchium.hub_reply_texts AS r
JOIN vetchium.federation_operations AS o ON o.operation_id = r.operation_id
WHERE r.state = 'pending'
  AND o.expires_at < now();

-- name: ListRemovedHubPostShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.hub_posts
WHERE state IN ('removed', 'taken_down')
  AND cleanup_done_at IS NULL
  AND (removed_at IS NULL OR removed_at < now() - interval '1 minute');
