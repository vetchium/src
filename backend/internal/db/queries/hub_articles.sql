-- Hub Articles (agent-guides/articles.md). The author's home tenant holds the
-- texts. Every write to one Article locks its hub_articles row first
-- (LockHubArticle, ART-VER-006). A write of the hub_posts row or of the image
-- references carries no audit event: it always runs beside an audited write of
-- the Article. No audit record holds a title, a text, or a slug (ART-GEN-005).

-- Creates a draft and its empty text (ART-GEN-002). The statement counts the
-- author's Articles and inserts only below cap_limit, with no lock: parallel
-- requests can overshoot by the number in flight (ART-LIM-002). Zero inserted
-- rows means the user is not active (user_active false), the plan refused
-- (plan_entitled false), or the limit is reached (limit_reached).
-- name: InsertHubArticle :one
WITH owned AS (
    SELECT count(*)::bigint AS articles
    FROM vetchium.hub_articles AS o
    WHERE o.author_hub_user_did = sqlc.arg(author_hub_user_did)
), inserted AS (
    INSERT INTO vetchium.hub_articles (article_id, author_hub_user_did, title)
    SELECT sqlc.arg(article_id), u.hub_user_did, sqlc.arg(title)
    FROM vetchium.hub_users AS u
    WHERE u.hub_user_did = sqlc.arg(author_hub_user_did)
      AND u.hub_user_state = 'active'
      AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
      AND (SELECT owned.articles FROM owned) < sqlc.arg(cap_limit)::bigint
    RETURNING article_id, author_hub_user_did
), text_row AS (
    INSERT INTO vetchium.hub_article_texts (article_id, body)
    SELECT inserted.article_id, '' FROM inserted
    RETURNING article_id
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article.created', 'hub_article',
        inserted.article_id, 'hub_user', inserted.author_hub_user_did::text,
        inserted.author_hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1)
    FROM inserted
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM inserted)::bigint AS inserted_rows,
    (SELECT count(*) FROM text_row)::bigint AS text_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows,
    ((SELECT owned.articles FROM owned)
        >= sqlc.arg(cap_limit)::bigint)::boolean AS limit_reached,
    EXISTS (
        SELECT 1 FROM vetchium.hub_users AS a
        WHERE a.hub_user_did = sqlc.arg(author_hub_user_did)
          AND a.hub_user_state = 'active'
    )::boolean AS user_active,
    EXISTS (
        SELECT 1 FROM vetchium.hub_users AS e
        WHERE e.hub_user_did = sqlc.arg(author_hub_user_did)
          AND e.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
    )::boolean AS plan_entitled;

-- The lock of every write to one Article (ART-VER-006). It reads only the
-- locked row; GetHubArticleContent reads the rest after it, so a statement
-- that waited sees what the other writer committed. No row means that the
-- Article is not the author's.
-- name: LockHubArticle :one
SELECT a.article_id, a.state, a.slug, a.title, a.tag_oids, a.revision,
    a.saved_revision, a.latest_version, a.created_at, a.updated_at,
    a.first_published_at
FROM vetchium.hub_articles AS a
WHERE a.article_id = sqlc.arg(article_id)
  AND a.author_hub_user_did = sqlc.arg(author_hub_user_did)
FOR NO KEY UPDATE;

-- The working text, the newest version's text (empty before the first),
-- whether the author's plan may write, and whether an administrator hides the
-- Article (MOD-PST-007). Run after LockHubArticle, which a hide also takes.
-- name: GetHubArticleContent :one
SELECT t.body, COALESCE(v.body, '')::text AS latest_body,
    (u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[]))::boolean
        AS plan_entitled,
    EXISTS (
        SELECT 1 FROM vetchium.hub_posts AS p
        WHERE p.post_id = a.article_id AND p.state = 'hidden'
    )::boolean AS post_hidden
FROM vetchium.hub_articles AS a
JOIN vetchium.hub_article_texts AS t ON t.article_id = a.article_id
JOIN vetchium.hub_users AS u ON u.hub_user_did = a.author_hub_user_did
LEFT JOIN vetchium.hub_article_versions AS v
    ON v.article_id = a.article_id AND v.version = a.latest_version
WHERE a.article_id = sqlc.arg(article_id)
  AND a.author_hub_user_did = sqlc.arg(author_hub_user_did);

-- Replaces the working copy and makes no version (ART-VER-001). No row means
-- a stale revision, a refused plan, or no such Article of the author.
-- name: UpdateHubArticleWorkingCopy :one
WITH updated AS (
    UPDATE vetchium.hub_articles AS a
    SET title = sqlc.arg(title), tag_oids = sqlc.narg(tag_oids)::text[],
        revision = a.revision + 1, updated_at = now()
    WHERE a.article_id = sqlc.arg(article_id)
      AND a.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND a.revision = sqlc.arg(revision)::integer
      AND EXISTS (
          SELECT 1 FROM vetchium.hub_users AS u
          WHERE u.hub_user_did = a.author_hub_user_did
            AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
      )
    RETURNING a.article_id, a.author_hub_user_did, a.revision
), written AS (
    UPDATE vetchium.hub_article_texts AS t
    SET body = sqlc.arg(body)
    FROM updated
    WHERE t.article_id = updated.article_id
    RETURNING t.article_id
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article.autosaved', 'hub_article',
        updated.article_id, 'hub_user', updated.author_hub_user_did::text,
        updated.author_hub_user_did, 'hub-api',
        jsonb_build_object('schema_version', 1, 'revision', updated.revision)
    FROM updated
    RETURNING audit_event_id
)
SELECT updated.revision,
    (SELECT count(*) FROM written)::bigint AS text_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows
FROM updated;

-- Copies the working copy into the next version (ART-VER-002, ART-VER-004).
-- The caller passes what it computed from the text (ART-RD-003, ART-RD-004).
-- No row means a refused plan or no such Article of the author.
-- name: InsertHubArticleVersion :one
WITH updated AS (
    UPDATE vetchium.hub_articles AS a
    SET latest_version = a.latest_version + 1, saved_revision = a.revision,
        updated_at = now()
    WHERE a.article_id = sqlc.arg(article_id)
      AND a.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND EXISTS (
          SELECT 1 FROM vetchium.hub_users AS u
          WHERE u.hub_user_did = a.author_hub_user_did
            AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
      )
    RETURNING a.article_id, a.author_hub_user_did, a.latest_version, a.title,
        a.tag_oids
), inserted AS (
    INSERT INTO vetchium.hub_article_versions (
        article_id, version, title, body, tag_oids, excerpt,
        excerpt_truncated, reading_minutes
    )
    SELECT updated.article_id, updated.latest_version, updated.title, t.body,
        updated.tag_oids, sqlc.arg(excerpt), sqlc.arg(excerpt_truncated),
        sqlc.arg(reading_minutes)
    FROM updated
    JOIN vetchium.hub_article_texts AS t ON t.article_id = updated.article_id
    RETURNING version, created_at
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article.version-saved', 'hub_article',
        updated.article_id, 'hub_user', updated.author_hub_user_did::text,
        updated.author_hub_user_did, 'hub-api',
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object('schema_version', 1,
            'version', updated.latest_version)
    FROM updated
    RETURNING audit_event_id
)
SELECT inserted.version, inserted.created_at,
    (SELECT count(*) FROM audit)::bigint AS audit_rows
FROM inserted;

-- Deletes all but the newest `keep` versions (ART-VER-004), in the transaction
-- that made one.
-- name: PruneHubArticleVersions :execrows
DELETE FROM vetchium.hub_article_versions AS v
USING vetchium.hub_articles AS a
WHERE a.article_id = sqlc.arg(article_id)
  AND v.article_id = a.article_id
  AND v.version <= a.latest_version - sqlc.arg(keep)::integer;

-- Changes the slug in every state (ART-SLG-003). A duplicate raises the unique
-- violation of hub_articles_author_slug_idx. No row means a refused plan or no
-- such Article of the author.
-- name: SetHubArticleSlug :one
WITH updated AS (
    UPDATE vetchium.hub_articles AS a
    SET slug = sqlc.arg(slug)::text, updated_at = now()
    WHERE a.article_id = sqlc.arg(article_id)
      AND a.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND EXISTS (
          SELECT 1 FROM vetchium.hub_users AS u
          WHERE u.hub_user_did = a.author_hub_user_did
            AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
      )
    RETURNING a.article_id, a.author_hub_user_did
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article.slug-set', 'hub_article',
        updated.article_id, 'hub_user', updated.author_hub_user_did::text,
        updated.author_hub_user_did, 'hub-api',
        jsonb_build_object('schema_version', 1)
    FROM updated
    RETURNING audit_event_id
)
SELECT updated.article_id,
    (SELECT count(*) FROM audit)::bigint AS audit_rows
FROM updated;

-- Marks an Article published (ART-PUB-001). The caller made the version first.
-- No row means a missing slug or version, a refused plan, or no such Article
-- of the author.
-- name: PublishHubArticle :one
WITH updated AS (
    UPDATE vetchium.hub_articles AS a
    SET state = 'published',
        first_published_at = COALESCE(a.first_published_at, now()),
        updated_at = now()
    WHERE a.article_id = sqlc.arg(article_id)
      AND a.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND a.slug IS NOT NULL
      AND a.latest_version > 0
      AND EXISTS (
          SELECT 1 FROM vetchium.hub_users AS u
          WHERE u.hub_user_did = a.author_hub_user_did
            AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
      )
    RETURNING a.article_id, a.author_hub_user_did, a.latest_version,
        a.first_published_at, a.updated_at
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article.published', 'hub_article',
        updated.article_id, 'hub_user', updated.author_hub_user_did::text,
        updated.author_hub_user_did, 'hub-api',
        jsonb_build_object('schema_version', 1,
            'version', updated.latest_version)
    FROM updated
    RETURNING audit_event_id
)
SELECT updated.first_published_at, updated.updated_at,
    (SELECT count(*) FROM audit)::bigint AS audit_rows
FROM updated;

-- Hides a published Article (ART-PUB-005). Every plan may. No row means that
-- the Article is not the author's or not published.
-- name: UnpublishHubArticle :one
WITH updated AS (
    UPDATE vetchium.hub_articles AS a
    SET state = 'unpublished', updated_at = now()
    WHERE a.article_id = sqlc.arg(article_id)
      AND a.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND a.state = 'published'
    RETURNING a.article_id, a.author_hub_user_did
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article.unpublished', 'hub_article',
        updated.article_id, 'hub_user', updated.author_hub_user_did::text,
        updated.author_hub_user_did, 'hub-api',
        jsonb_build_object('schema_version', 1)
    FROM updated
    RETURNING audit_event_id
)
SELECT updated.article_id,
    (SELECT count(*) FROM audit)::bigint AS audit_rows
FROM updated;

-- Removes an Article for good, with its text, versions, and image references
-- (ART-PUB-008). The caller ends the image references first, so that their
-- images are marked unused, and removes the Article post.
-- name: DeleteHubArticle :one
WITH deleted AS (
    DELETE FROM vetchium.hub_articles AS a
    WHERE a.article_id = sqlc.arg(article_id)
      AND a.author_hub_user_did = sqlc.arg(author_hub_user_did)
    RETURNING a.article_id, a.author_hub_user_did, a.state
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_hub_user_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'hub.article.deleted', 'hub_article',
        deleted.article_id, 'hub_user', deleted.author_hub_user_did::text,
        deleted.author_hub_user_did, 'hub-api',
        jsonb_build_object('schema_version', 1, 'state', deleted.state)
    FROM deleted
    RETURNING audit_event_id
)
SELECT deleted.article_id,
    (SELECT count(*) FROM audit)::bigint AS audit_rows
FROM deleted;

-- ---------------------------------------------------------------------------
-- The Article post (ART-ID-001)
-- ---------------------------------------------------------------------------

-- The first publish: the post and its pending fan-out row (ART-PUB-003). As
-- InsertHubPost, it inserts only below the daily cap of PST-POS-003, with no
-- lock. Zero inserted rows means the cap is reached (cap_reached), the user
-- is not active, or the plan refused.
-- name: InsertHubArticlePost :one
WITH recent AS (
    SELECT count(*)::bigint AS posts
    FROM vetchium.hub_posts AS r
    WHERE r.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND r.created_at > sqlc.arg(since)::timestamptz
), inserted AS (
    INSERT INTO vetchium.hub_posts (
        post_id, author_hub_user_did, kind, allow_replies, tag_oids
    )
    SELECT sqlc.arg(post_id), u.hub_user_did, 'article',
        sqlc.arg(allow_replies), sqlc.narg(tag_oids)::text[]
    FROM vetchium.hub_users AS u
    WHERE u.hub_user_did = sqlc.arg(author_hub_user_did)
      AND u.hub_user_state = 'active'
      AND u.hub_plan_oid = ANY(sqlc.arg(entitled_plan_oids)::text[])
      AND (SELECT recent.posts FROM recent) < sqlc.arg(cap_limit)::bigint
    RETURNING post_id, version, created_at
), fanout AS (
    INSERT INTO vetchium.hub_post_fanouts (post_id, created_at)
    SELECT inserted.post_id, inserted.created_at FROM inserted
    RETURNING post_id
)
SELECT (SELECT count(*) FROM inserted)::bigint AS inserted_rows,
    (SELECT count(*) FROM fanout)::bigint AS fanout_rows,
    COALESCE((SELECT max(inserted.version) FROM inserted), 0)::bigint
        AS version,
    ((SELECT recent.posts FROM recent) >= sqlc.arg(cap_limit)::bigint)::boolean
        AS cap_reached;

-- A later publish shows an unpublished post again (ART-PUB-004). A NULL
-- allow_replies keeps the stored one. The post takes the tags of the newest
-- version, and a version made while the Article was unpublished counts as an
-- edit (ART-VER-003).
-- name: SetHubArticlePostLive :execrows
UPDATE vetchium.hub_posts AS p
SET state = 'live',
    allow_replies = COALESCE(sqlc.narg(allow_replies)::boolean, p.allow_replies),
    tag_oids = v.tag_oids,
    revision = p.revision
        + (v.created_at > COALESCE(p.edited_at, p.created_at))::integer,
    edited_at = CASE
        WHEN v.created_at > COALESCE(p.edited_at, p.created_at)
            THEN v.created_at
        ELSE p.edited_at
    END,
    version = p.version + 1
FROM vetchium.hub_articles AS a
JOIN vetchium.hub_article_versions AS v
    ON v.article_id = a.article_id AND v.version = a.latest_version
WHERE a.article_id = sqlc.arg(post_id)
  AND p.post_id = a.article_id
  AND p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.kind = 'article'
  AND p.state = 'unpublished';

-- name: SetHubArticlePostUnpublished :execrows
UPDATE vetchium.hub_posts AS p
SET state = 'unpublished', version = p.version + 1
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.kind = 'article'
  AND p.state = 'live';

-- A version that readers see changes the post's tags, revision, and edit time
-- (ART-VER-003).
-- name: UpdateHubArticlePostForVersion :execrows
UPDATE vetchium.hub_posts AS p
SET tag_oids = sqlc.narg(tag_oids)::text[], revision = p.revision + 1,
    version = p.version + 1, edited_at = now()
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.kind = 'article'
  AND p.state = 'live';

-- Deleting an Article removes its post as PST-POS-007 does (ART-PUB-008), so
-- post cleanup runs. Zero rows means that it was never published.
-- name: RemoveHubArticlePost :execrows
UPDATE vetchium.hub_posts AS p
SET state = 'removed', removed_at = now(), version = p.version + 1
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.kind = 'article'
  AND p.state IN ('live', 'unpublished', 'hidden');

-- ---------------------------------------------------------------------------
-- Image references (ART-IMG-002, ART-IMG-003)
-- ---------------------------------------------------------------------------

-- Locks the author's images whose references the Article holds or is about to
-- hold, before ReplaceHubArticleImageRefs reads the other references: without
-- it two Articles that drop a shared image at once would each still see the
-- other's reference. The order keeps two writers from deadlocking.
-- name: LockHubArticleImagesForRefs :many
SELECT o.object_id
FROM vetchium.hub_article_image_objects AS o
WHERE o.hub_user_did = sqlc.arg(author_hub_user_did)
  AND (
        o.object_id = ANY(sqlc.arg(object_ids)::uuid[])
        OR o.object_id IN (
            SELECT r.object_id FROM vetchium.hub_article_image_refs AS r
            WHERE r.article_id = sqlc.arg(article_id)
        )
    )
ORDER BY o.object_id
FOR NO KEY UPDATE;

-- Makes the Article's references the author's active images among object_ids,
-- which are those that its working copy and newest version name. Only the
-- changed rows are written. An image whose last reference ends is marked
-- unused; a referenced one is not. Run after LockHubArticleImagesForRefs.
-- name: ReplaceHubArticleImageRefs :one
WITH wanted AS (
    SELECT o.object_id
    FROM vetchium.hub_article_image_objects AS o
    WHERE o.hub_user_did = sqlc.arg(author_hub_user_did)
      AND o.state = 'active'
      AND o.object_id = ANY(sqlc.arg(object_ids)::uuid[])
), dropped AS (
    DELETE FROM vetchium.hub_article_image_refs AS r
    WHERE r.article_id = sqlc.arg(article_id)::text
      AND r.object_id NOT IN (SELECT wanted.object_id FROM wanted)
    RETURNING r.object_id
), added AS (
    INSERT INTO vetchium.hub_article_image_refs (article_id, object_id)
    SELECT sqlc.arg(article_id)::text, wanted.object_id FROM wanted
    ON CONFLICT (article_id, object_id, country_shard_id) DO NOTHING
    RETURNING object_id
), referenced AS (
    UPDATE vetchium.hub_article_image_objects AS o
    SET unreferenced_at = NULL
    FROM wanted
    WHERE o.object_id = wanted.object_id AND o.unreferenced_at IS NOT NULL
    RETURNING o.object_id
), unused AS (
    -- The statement does not see its own delete, so it leaves out this
    -- Article's references.
    UPDATE vetchium.hub_article_image_objects AS o
    SET unreferenced_at = now()
    FROM dropped
    WHERE o.object_id = dropped.object_id
      AND o.state = 'active'
      AND NOT EXISTS (
          SELECT 1 FROM vetchium.hub_article_image_refs AS other
          WHERE other.object_id = o.object_id
            AND other.article_id <> sqlc.arg(article_id)::text
      )
    RETURNING o.object_id
)
SELECT (SELECT count(*) FROM added)::bigint AS added_rows,
    (SELECT count(*) FROM dropped)::bigint AS dropped_rows,
    (SELECT count(*) FROM referenced)::bigint AS referenced_rows,
    (SELECT count(*) FROM unused)::bigint AS unused_rows;

-- ---------------------------------------------------------------------------
-- Reads
-- ---------------------------------------------------------------------------

-- The author's Articles without texts, newest change first (ART-RD-007).
-- name: ListMyHubArticles :many
SELECT a.article_id, a.state, a.slug, a.title, a.revision, a.saved_revision,
    a.latest_version, a.updated_at, a.first_published_at
FROM vetchium.hub_articles AS a
WHERE a.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND (
        sqlc.narg(state)::vetchium.hub_article_state IS NULL
        OR a.state = sqlc.narg(state)::vetchium.hub_article_state
    )
  AND (
        sqlc.narg(before_updated_at)::timestamptz IS NULL
        OR (a.updated_at, a.article_id) < (
            sqlc.narg(before_updated_at)::timestamptz,
            sqlc.narg(before_article_id)::text COLLATE "C"
        )
    )
ORDER BY a.updated_at DESC, a.article_id DESC
LIMIT sqlc.arg(page_limit);

-- name: CountMyHubArticles :one
SELECT count(*) FILTER (WHERE a.state = 'draft')::integer AS draft,
    count(*) FILTER (WHERE a.state = 'published')::integer AS published,
    count(*) FILTER (WHERE a.state = 'unpublished')::integer AS unpublished
FROM vetchium.hub_articles AS a
WHERE a.author_hub_user_did = sqlc.arg(author_hub_user_did);

-- The working copy (ART-RD-009).
-- name: GetMyHubArticle :one
SELECT a.article_id, a.state, a.slug, a.title, a.tag_oids, t.body, a.revision,
    a.saved_revision, a.latest_version, a.updated_at, a.first_published_at
FROM vetchium.hub_articles AS a
JOIN vetchium.hub_article_texts AS t ON t.article_id = a.article_id
WHERE a.article_id = sqlc.arg(article_id)
  AND a.author_hub_user_did = sqlc.arg(author_hub_user_did);

-- Newest first, without texts (ART-RD-008). An Article keeps few versions, so
-- the list has no pagination. No row also means that the Article is not the
-- author's or has no version; GetMyHubArticle tells which.
-- name: ListHubArticleVersions :many
SELECT v.version, v.title, v.created_at
FROM vetchium.hub_article_versions AS v
JOIN vetchium.hub_articles AS a ON a.article_id = v.article_id
WHERE v.article_id = sqlc.arg(article_id)
  AND a.author_hub_user_did = sqlc.arg(author_hub_user_did)
ORDER BY v.version DESC;

-- name: GetHubArticleVersion :one
SELECT v.version, v.title, v.body, v.tag_oids, v.created_at
FROM vetchium.hub_article_versions AS v
JOIN vetchium.hub_articles AS a ON a.article_id = v.article_id
WHERE v.article_id = sqlc.arg(article_id)
  AND v.version = sqlc.arg(version)::integer
  AND a.author_hub_user_did = sqlc.arg(author_hub_user_did);

-- The newest version of a published Article at its author's slug
-- (ART-RD-005). The post row is read with GetHubPostsByIDs.
-- name: GetHubPublishedArticleBySlug :one
SELECT a.article_id, v.body
FROM vetchium.hub_articles AS a
JOIN vetchium.hub_article_versions AS v
    ON v.article_id = a.article_id AND v.version = a.latest_version
WHERE a.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND a.slug = sqlc.arg(slug)::text
  AND a.state = 'published';

-- What the cards of Article posts show (ART-RD-002). It never reads a full
-- text (ART-RD-003).
-- name: GetHubArticleCards :many
SELECT a.article_id, a.slug, v.title, v.excerpt, v.excerpt_truncated,
    v.reading_minutes, v.created_at AS updated_at
FROM vetchium.hub_articles AS a
JOIN vetchium.hub_article_versions AS v
    ON v.article_id = a.article_id AND v.version = a.latest_version
WHERE a.article_id = ANY(sqlc.arg(article_ids)::text[])
  AND a.state = 'published';
