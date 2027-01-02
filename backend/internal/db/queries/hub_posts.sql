-- Hub timeline posts (agent-guides/posts.md, Posts). The author's tenant holds
-- the words. A write that runs alone carries its audit event; the audit never
-- holds words.

-- The OIDs in the argument that the Opening tag catalog lacks, each once, in
-- input order (PST-TAG-003).
-- name: UnknownOpeningTags :many
SELECT t.tag_oid::text AS tag_oid
FROM unnest(sqlc.arg(tag_oids)::text[]) WITH ORDINALITY AS t (tag_oid, position)
WHERE NOT EXISTS (
    SELECT 1 FROM vetchium.opening_tags AS o WHERE o.tag_oid = t.tag_oid
)
GROUP BY t.tag_oid
ORDER BY min(t.position);

-- Creates a top-level post (PST-POS-001) and its pending fan-out row. The
-- statement counts the author's posts since `since` and inserts only below
-- cap_limit, with no lock: parallel requests of one author can overshoot the
-- cap by the number in flight (PST-POS-003). Zero inserted rows means the cap
-- is reached (cap_reached), the user is not active (user_active false), or
-- the plan refused: the plan gate sits in the statement, not in the caller. A
-- NULL tag_oids stores no tags.
-- name: InsertHubPost :one
WITH recent AS (
    SELECT count(*)::bigint AS posts
    FROM vetchium.hub_posts AS r
    WHERE r.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND r.created_at > sqlc.arg(since)::timestamptz
), inserted AS (
    INSERT INTO vetchium.hub_posts (
        post_id, author_hub_user_did, kind, body, allow_replies, tag_oids
    )
    SELECT sqlc.arg(post_id), u.hub_user_did, 'post', sqlc.arg(body),
        sqlc.arg(allow_replies), sqlc.narg(tag_oids)::text[]
    FROM vetchium.hub_users AS u
    WHERE u.hub_user_did = sqlc.arg(author_hub_user_did)
      AND u.hub_user_state = 'active'
      AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
      AND (SELECT recent.posts FROM recent) < sqlc.arg(cap_limit)::bigint
    RETURNING post_id, author_hub_user_did, kind, created_at
), fanout AS (
    INSERT INTO vetchium.hub_post_fanouts (post_id, created_at)
    SELECT inserted.post_id, inserted.created_at FROM inserted
    RETURNING post_id
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.post.created', 'hub_post',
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
    ((SELECT recent.posts FROM recent) >= sqlc.arg(cap_limit)::bigint)::boolean
        AS cap_reached,
    EXISTS (
        SELECT 1 FROM vetchium.hub_users AS a
        WHERE a.hub_user_did = sqlc.arg(author_hub_user_did)
          AND a.hub_user_state = 'active'
    )::boolean AS user_active;

-- Edits a live post inside its 30-minute window (PST-POS-006). It keeps the
-- old body and tags as a revision in the same statement. A NULL tag_oids
-- clears the tags. Zero updated rows means a
-- condition failed; GetHubPostEditState tells which one.
-- name: EditHubPost :one
WITH target AS (
    SELECT p.post_id, p.author_hub_user_did, p.body, p.tag_oids, p.revision
    FROM vetchium.hub_posts AS p
    WHERE p.post_id = sqlc.arg(post_id)
      AND p.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND p.kind NOT IN ('repeat', 'article')
      AND p.state = 'live'
      AND p.revision = sqlc.arg(revision)::integer
      AND p.created_at > now() - interval '30 minutes'
      AND (
            p.kind <> 'post'
            OR EXISTS (
                SELECT 1 FROM vetchium.hub_users AS u
                WHERE u.hub_user_did = p.author_hub_user_did
                  AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
            )
        )
    FOR NO KEY UPDATE
), kept AS (
    INSERT INTO vetchium.hub_post_revisions (post_id, revision, body, tag_oids)
    SELECT target.post_id, target.revision, target.body, target.tag_oids
    FROM target
    RETURNING post_id
), updated AS (
    UPDATE vetchium.hub_posts AS p
    SET body = sqlc.arg(body), tag_oids = sqlc.narg(tag_oids)::text[],
        revision = p.revision + 1,
        version = p.version + 1, edited_at = now()
    FROM target
    WHERE p.post_id = target.post_id
    RETURNING p.post_id, p.author_hub_user_did, p.revision, p.version
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.post.edited', 'hub_post',
        updated.post_id, 'hub_user', updated.author_hub_user_did::text,
        updated.author_hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1, 'revision', updated.revision)
    FROM updated
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM updated)::bigint AS updated_rows,
    (SELECT count(*) FROM kept)::bigint AS kept_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows;

-- Tells the handler why EditHubPost changed no row. window_open uses the
-- database clock, as the edit does.
-- name: GetHubPostEditState :one
SELECT p.kind, p.state, p.revision, p.version,
    (p.created_at > now() - interval '30 minutes') AS window_open,
    (u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])) AS plan_entitled
FROM vetchium.hub_posts AS p
JOIN vetchium.hub_users AS u ON u.hub_user_did = p.author_hub_user_did
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.kind NOT IN ('repeat', 'article');

-- Removal clears the words and the revisions in one statement (PST-POS-007).
-- name: RemoveHubPost :one
WITH target AS (
    SELECT p.post_id
    FROM vetchium.hub_posts AS p
    WHERE p.post_id = sqlc.arg(post_id)
      AND p.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND p.kind NOT IN ('repeat', 'article')
      -- The author can remove a hidden post (MOD-PST-007).
      AND p.state IN ('live', 'hidden')
    FOR NO KEY UPDATE
), removed AS (
    UPDATE vetchium.hub_posts AS p
    SET state = 'removed', body = NULL, removed_at = now(),
        version = p.version + 1
    FROM target
    WHERE p.post_id = target.post_id
    RETURNING p.post_id, p.author_hub_user_did, p.kind, p.version
), cleared AS (
    DELETE FROM vetchium.hub_post_revisions AS r
    USING removed
    WHERE r.post_id = removed.post_id
    RETURNING r.post_id
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.post.removed', 'hub_post',
        removed.post_id, 'hub_user', removed.author_hub_user_did::text,
        removed.author_hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1, 'kind', removed.kind)
    FROM removed
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM removed)::bigint AS removed_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows,
    COALESCE((SELECT max(removed.version) FROM removed), 0)::bigint
        AS version;

-- Changes allow_replies of a live post (PST-POS-005).
-- name: SetHubPostAllowReplies :one
WITH updated AS (
    UPDATE vetchium.hub_posts AS p
    SET allow_replies = sqlc.arg(allow_replies), version = p.version + 1
    WHERE p.post_id = sqlc.arg(post_id)
      AND p.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND p.kind <> 'repeat'
      AND p.state = 'live'
    RETURNING p.post_id, p.author_hub_user_did, p.allow_replies, p.version
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.post.replies-set', 'hub_post',
        updated.post_id, 'hub_user', updated.author_hub_user_did::text,
        updated.author_hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1,
            'allow_replies', updated.allow_replies)
    FROM updated
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM updated)::bigint AS updated_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows;

-- name: ListHubPostsByAuthor :many
SELECT p.post_id, p.kind, p.body, p.allow_replies, p.tag_oids,
    COALESCE(c.reply_count, 0)::integer AS reply_count,
    COALESCE(c.quote_count, 0)::integer AS quote_count,
    COALESCE(c.repeat_count, 0)::integer AS repeat_count, p.revision, p.version,
    p.created_at, p.edited_at, p.quote_target_type,
    p.quote_owner_principal_type, p.quote_owner_did, p.quote_owner_address,
    p.quote_owner_country_shard_id, p.quote_target_id, p.state
FROM vetchium.hub_posts AS p
LEFT JOIN vetchium.hub_post_counters AS c ON c.post_id = p.post_id
WHERE p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  -- include_hidden is set only for the author (MOD-PST-006).
  AND p.state IN ('live', 'hidden')
  AND (p.state = 'live' OR sqlc.arg(include_hidden)::boolean)
  AND (
        sqlc.narg(before_created_at)::timestamptz IS NULL
        OR (p.created_at, p.post_id) < (
            sqlc.narg(before_created_at)::timestamptz,
            sqlc.narg(before_post_id)::text COLLATE "C"
        )
    )
ORDER BY p.created_at DESC, p.post_id DESC
LIMIT sqlc.arg(page_limit);

-- An author's published Articles (ART-RD-006). The kind is a literal so that
-- hub_posts_author_article_idx serves the order.
-- name: ListHubArticlePostsByAuthor :many
SELECT p.post_id, p.kind, p.body, p.allow_replies, p.tag_oids,
    COALESCE(c.reply_count, 0)::integer AS reply_count,
    COALESCE(c.quote_count, 0)::integer AS quote_count,
    COALESCE(c.repeat_count, 0)::integer AS repeat_count, p.revision, p.version,
    p.created_at, p.edited_at, p.quote_target_type,
    p.quote_owner_principal_type, p.quote_owner_did, p.quote_owner_address,
    p.quote_owner_country_shard_id, p.quote_target_id, p.state
FROM vetchium.hub_posts AS p
LEFT JOIN vetchium.hub_post_counters AS c ON c.post_id = p.post_id
WHERE p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.state IN ('live', 'hidden')
  AND (p.state = 'live' OR sqlc.arg(include_hidden)::boolean)
  AND p.kind = 'article'
  AND (
        sqlc.narg(before_created_at)::timestamptz IS NULL
        OR (p.created_at, p.post_id) < (
            sqlc.narg(before_created_at)::timestamptz,
            sqlc.narg(before_post_id)::text COLLATE "C"
        )
    )
ORDER BY p.created_at DESC, p.post_id DESC
LIMIT sqlc.arg(page_limit);

-- name: GetHubPostsByIDs :many
SELECT p.post_id, p.kind, p.body, p.allow_replies, p.tag_oids,
    COALESCE(c.reply_count, 0)::integer AS reply_count,
    COALESCE(c.quote_count, 0)::integer AS quote_count,
    COALESCE(c.repeat_count, 0)::integer AS repeat_count, p.revision, p.version,
    p.created_at, p.edited_at, p.quote_target_type,
    p.quote_owner_principal_type, p.quote_owner_did, p.quote_owner_address,
    p.quote_owner_country_shard_id, p.quote_target_id, p.state
FROM vetchium.hub_posts AS p
LEFT JOIN vetchium.hub_post_counters AS c ON c.post_id = p.post_id
WHERE p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.post_id = ANY(sqlc.arg(post_ids)::text[])
  AND p.kind <> 'repeat'
  AND p.state IN ('live', 'hidden')
  AND (p.state = 'live' OR sqlc.arg(include_hidden)::boolean)
  -- A thread read has no card read to leave a suspended owner's post out
  -- (MOD-USR-003).
  AND EXISTS (
      SELECT 1 FROM vetchium.hub_users AS u
      WHERE u.hub_user_did = p.author_hub_user_did
        AND u.hub_user_state = 'active'
  );

-- Card fields of one active user (PST-POS-009). The picture is the active
-- object; the caller signs its URL.
-- name: GetHubCardByDID :one
SELECT u.handle, u.profile_alias, u.display_name,
    picture.object_id AS picture_object_id
FROM vetchium.hub_users AS u
LEFT JOIN LATERAL (
    SELECT p.object_id
    FROM vetchium.hub_profile_picture_objects AS p
    WHERE p.hub_user_did = u.hub_user_did AND p.state = 'active'
) AS picture ON true
WHERE u.hub_user_did = sqlc.arg(hub_user_did)
  AND u.hub_user_state = 'active';

-- Card fields of the active users this tenant homes, by permanent handle
-- (PST-THR-007).
-- name: GetHubCardsByHandles :many
SELECT u.handle, u.profile_alias, u.display_name,
    picture.object_id AS picture_object_id
FROM vetchium.hub_users AS u
LEFT JOIN LATERAL (
    SELECT p.object_id
    FROM vetchium.hub_profile_picture_objects AS p
    WHERE p.hub_user_did = u.hub_user_did AND p.state = 'active'
) AS picture ON true
WHERE u.handle = ANY(sqlc.arg(handles)::text[])
  AND u.hub_user_state = 'active';

-- Live posts by ID of any author this tenant holds, for batched reads
-- (PST-QTE-009). The caller matches each post to the owner it asked about.
-- name: GetHubLivePostsByIDs :many
SELECT p.post_id, p.author_hub_user_did, p.kind, p.body, p.allow_replies,
    p.tag_oids, COALESCE(c.reply_count, 0)::integer AS reply_count,
    COALESCE(c.quote_count, 0)::integer AS quote_count,
    COALESCE(c.repeat_count, 0)::integer AS repeat_count, p.revision,
    p.version, p.created_at, p.edited_at, p.quote_target_type,
    p.quote_owner_principal_type, p.quote_owner_did, p.quote_owner_address,
    p.quote_owner_country_shard_id, p.quote_target_id, p.state
FROM vetchium.hub_posts AS p
LEFT JOIN vetchium.hub_post_counters AS c ON c.post_id = p.post_id
WHERE p.post_id = ANY(sqlc.arg(post_ids)::text[])
  AND p.kind <> 'repeat'
  -- A hidden post only of the viewer who wrote it (MOD-PST-006). NULL for a
  -- read that no author gets hidden words through, such as an embed.
  AND p.state IN ('live', 'hidden')
  AND (p.state = 'live'
       OR p.author_hub_user_did = sqlc.narg(viewer_hub_user_did)::uuid);

-- The users this tenant homes, whether or not their account is active: a
-- suspended author is missing here and must not be looked for elsewhere
-- (MOD-USR-003).
-- name: GetHomedHubUserDIDs :many
SELECT hub_user_did
FROM vetchium.hub_users
WHERE hub_user_did = ANY(sqlc.arg(hub_user_dids)::uuid[])
  AND hub_user_state <> 'provisioning';

-- Card fields of the active users this tenant homes, by DID (PST-POS-009).
-- name: GetHubCardsByDIDs :many
SELECT u.hub_user_did, u.handle, u.profile_alias, u.display_name,
    picture.object_id AS picture_object_id
FROM vetchium.hub_users AS u
LEFT JOIN LATERAL (
    SELECT p.object_id
    FROM vetchium.hub_profile_picture_objects AS p
    WHERE p.hub_user_did = u.hub_user_did AND p.state = 'active'
) AS picture ON true
WHERE u.hub_user_did = ANY(sqlc.arg(hub_user_dids)::uuid[])
  AND u.hub_user_state = 'active';
