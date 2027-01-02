-- Hub quote posts (agent-guides/posts.md, Quotes). The quoter's tenant holds
-- the quote post and its words (hub_posts); the target owner's tenant holds one
-- hub_post_quotes row for each quote of a timeline post. A query that always
-- runs beside an audited statement carries no audit CTE; the caller writes the
-- event. The audit never holds words.

-- ---------------------------------------------------------------------------
-- Quoter side
-- ---------------------------------------------------------------------------

-- Creates a quote post (PST-QTE-001, PST-QTE-004) and its pending fan-out row.
-- Every tier quotes, so the statement has no plan gate. It counts the
-- author's posts since `since` and inserts only below cap_limit, with no lock
-- (PST-POS-003). Zero inserted rows means the cap is reached (cap_reached) or
-- the user is not active (user_active false).
-- name: InsertHubQuotePost :one
WITH recent AS (
    SELECT count(*)::bigint AS posts
    FROM vetchium.hub_posts AS r
    WHERE r.author_hub_user_did = sqlc.arg(author_hub_user_did)
      AND r.created_at > sqlc.arg(since)::timestamptz
), inserted AS (
    INSERT INTO vetchium.hub_posts (
        post_id, author_hub_user_did, kind, body, allow_replies, tag_oids,
        quote_target_type, quote_owner_principal_type, quote_owner_did,
        quote_owner_address, quote_owner_country_shard_id, quote_target_id
    )
    SELECT sqlc.arg(post_id), u.hub_user_did, 'quote', sqlc.arg(body),
        sqlc.arg(allow_replies), sqlc.narg(tag_oids)::text[],
        sqlc.arg(quote_target_type), sqlc.arg(quote_owner_principal_type)::text,
        sqlc.arg(quote_owner_did), sqlc.arg(quote_owner_address)::text,
        sqlc.arg(quote_owner_country_shard_id)::integer,
        sqlc.arg(quote_target_id)::text
    FROM vetchium.hub_users AS u
    WHERE u.hub_user_did = sqlc.arg(author_hub_user_did)
      AND u.hub_user_state = 'active'
      AND (SELECT recent.posts FROM recent) < sqlc.arg(cap_limit)::bigint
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
    SELECT sqlc.arg(tenant_id), 'hub.post.quoted', 'hub_post',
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

-- Locks a live or hidden post of the author and returns its quote target, so
-- removal can tell the target owner (PST-QTE-006). No row means the post is not
-- the author's, or is neither.
-- name: GetHubPostQuoteRefForRemoval :one
SELECT p.kind, p.quote_target_type, p.quote_owner_did, p.quote_target_id
FROM vetchium.hub_posts AS p
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.kind NOT IN ('repeat', 'article')
  AND p.state IN ('live', 'hidden')
FOR NO KEY UPDATE;

-- ---------------------------------------------------------------------------
-- Target owner side
-- ---------------------------------------------------------------------------

-- The state and the author of a target post (PST-QTE-003). A plain read:
-- counts move through hub_post_count_deltas, so no receiver locks the post.
-- owner_active gates the reads (MOD-USR-003); the events of quotes and
-- Repeats ignore it, so counts do not change with a suspension.
-- name: GetHubPostForQuote :one
SELECT p.post_id, p.author_hub_user_did, p.state,
    EXISTS (
        SELECT 1 FROM vetchium.hub_users AS u
        WHERE u.hub_user_did = p.author_hub_user_did
          AND u.hub_user_state = 'active'
    )::boolean AS owner_active
FROM vetchium.hub_posts AS p
WHERE p.post_id = sqlc.arg(post_id)
  AND p.kind <> 'repeat';

-- The quote rows of quote posts, for embed reads (PST-QTE-009).
-- name: GetHubPostQuotesByQuoteIDs :many
SELECT q.target_post_id, q.quoter_hub_user_did, q.quote_post_id
FROM vetchium.hub_post_quotes AS q
WHERE q.quote_post_id = ANY(sqlc.arg(quote_post_ids)::text[]);

-- A redelivered event inserts nothing, and neither does one whose target is
-- not live at the insert (a removal can commit after the receiver's read, and
-- cleanup waits longer than the statement timeout, PST-RPL-013); zero rows
-- tells the caller to skip the count change.
-- name: InsertHubPostQuote :execrows
INSERT INTO vetchium.hub_post_quotes (
    target_post_id, quoter_hub_user_did, quoter_handle,
    quoter_country_shard_id, quote_post_id
)
SELECT sqlc.arg(target_post_id)::text, sqlc.arg(quoter_hub_user_did)::uuid,
    sqlc.arg(quoter_handle)::text, sqlc.arg(quoter_country_shard_id)::integer,
    sqlc.arg(quote_post_id)::text
WHERE EXISTS (
    SELECT 1 FROM vetchium.hub_posts AS p
    WHERE p.post_id = sqlc.arg(target_post_id) AND p.state = 'live'
)
ON CONFLICT (target_post_id, quote_post_id, country_shard_id) DO NOTHING;

-- Records one change to a post's quote count, applied by the count job
-- (PST-QTE-006).
-- name: InsertHubPostQuoteDelta :exec
INSERT INTO vetchium.hub_post_count_deltas (post_id, quote_delta)
VALUES (sqlc.arg(post_id), sqlc.arg(delta)::integer);

-- The receiver of hub-post-unquoted (PST-QTE-006). Zero rows means the quote
-- was never recorded, so the caller reduces no count.
-- name: DeleteHubPostQuote :execrows
DELETE FROM vetchium.hub_post_quotes AS q
WHERE q.target_post_id = sqlc.arg(target_post_id)
  AND q.quote_post_id = sqlc.arg(quote_post_id);

-- name: GetHubPostQuote :one
SELECT q.target_post_id, q.quoter_hub_user_did, q.quoter_handle,
    q.quoter_country_shard_id, q.quote_post_id, q.created_at
FROM vetchium.hub_post_quotes AS q
WHERE q.target_post_id = sqlc.arg(target_post_id)
  AND q.quote_post_id = sqlc.arg(quote_post_id);

-- One page of the quote list (PST-QTE-012). The caller asks for one row more
-- than the page size.
-- name: ListHubPostQuotes :many
SELECT q.quoter_hub_user_did, q.quoter_handle, q.quoter_country_shard_id,
    q.quote_post_id, q.created_at
FROM vetchium.hub_post_quotes AS q
WHERE q.target_post_id = sqlc.arg(target_post_id)
  AND (
        sqlc.narg(before_created_at)::timestamptz IS NULL
        OR (q.created_at, q.quote_post_id) < (
            sqlc.narg(before_created_at)::timestamptz,
            sqlc.narg(before_quote_post_id)::text COLLATE "C"
        )
    )
ORDER BY q.created_at DESC, q.quote_post_id DESC
LIMIT sqlc.arg(page_limit);

-- Deletes one batch of a removed post's quote rows (PST-RPL-013).
-- name: DeleteHubPostQuotesPage :execrows
WITH doomed AS (
    SELECT q.target_post_id, q.quote_post_id
    FROM vetchium.hub_post_quotes AS q
    WHERE q.target_post_id = sqlc.arg(target_post_id)
    ORDER BY q.quote_post_id
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE
)
DELETE FROM vetchium.hub_post_quotes AS q
USING doomed
WHERE q.target_post_id = doomed.target_post_id
  AND q.quote_post_id = doomed.quote_post_id;
