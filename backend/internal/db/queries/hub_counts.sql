-- The count job (agent-guides/posts.md, PST-RPL-014): it takes a bounded batch
-- of delta rows, sums them for each target, and applies each sum once. The
-- caller writes the one audit event of the batch.

-- Takes the fixed lock that serializes count commits for the rest of the
-- transaction; false means another worker holds it. Two overlapping workers
-- (a deploy) would otherwise apply deltas out of order against the 0 floor and
-- could deadlock on the counter rows.
-- name: TryLockHubCountApplication :one
SELECT pg_try_advisory_xact_lock(
    hashtextextended('vetchium.hub-count-application', 0)
)::boolean AS locked;

-- Takes up to batch post count deltas and applies their sums in one statement.
-- A post that is gone (retention) gets no counter row. Existing counter rows
-- take the signed sum; a new row starts at the sum clamped at 0. The child
-- row count of a parent reply adds only the positive part (PST-RPL-014).
-- name: ApplyHubPostCountDeltas :one
WITH picked AS MATERIALIZED (
    SELECT t.delta_id, t.post_id
    FROM vetchium.hub_post_count_deltas AS t
    WHERE t.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY t.delta_id
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
), locked AS MATERIALIZED (
    -- Taken before any counter or reply row. A post's delete takes the post
    -- first and cascades to those rows, so the two cannot deadlock. SKIP
    -- LOCKED leaves a post that is being deleted to a later run.
    SELECT p.post_id
    FROM vetchium.hub_posts AS p
    WHERE p.country_shard_id = sqlc.arg(country_shard_id)
      AND p.post_id IN (SELECT picked.post_id FROM picked)
    FOR KEY SHARE SKIP LOCKED
), taken AS (
    DELETE FROM vetchium.hub_post_count_deltas AS d
    USING picked
    WHERE d.delta_id = picked.delta_id
      AND (
          picked.post_id IN (SELECT locked.post_id FROM locked)
          OR NOT EXISTS (
              SELECT 1 FROM vetchium.hub_posts AS gone
              WHERE gone.post_id = picked.post_id
          )
      )
    RETURNING d.post_id, d.parent_reply_id, d.reply_delta, d.child_delta,
        d.child_row_delta, d.quote_delta, d.repeat_delta
), per_post AS (
    SELECT t.post_id, sum(t.reply_delta)::integer AS reply_delta,
        sum(t.quote_delta)::integer AS quote_delta,
        sum(t.repeat_delta)::integer AS repeat_delta
    FROM taken AS t
    GROUP BY t.post_id
    HAVING sum(t.reply_delta) <> 0 OR sum(t.quote_delta) <> 0
        OR sum(t.repeat_delta) <> 0
), existing AS (
    UPDATE vetchium.hub_post_counters AS c
    SET reply_count = GREATEST(c.reply_count + pp.reply_delta, 0),
        quote_count = GREATEST(c.quote_count + pp.quote_delta, 0),
        repeat_count = GREATEST(c.repeat_count + pp.repeat_delta, 0)
    FROM per_post AS pp
    WHERE c.post_id = pp.post_id
    RETURNING c.post_id
), fresh AS (
    INSERT INTO vetchium.hub_post_counters AS c (
        post_id, reply_count, quote_count, repeat_count
    )
    SELECT pp.post_id, GREATEST(pp.reply_delta, 0),
        GREATEST(pp.quote_delta, 0), GREATEST(pp.repeat_delta, 0)
    FROM per_post AS pp
    JOIN vetchium.hub_posts AS p ON p.post_id = pp.post_id
    WHERE NOT EXISTS (
        SELECT 1 FROM vetchium.hub_post_counters AS e
        WHERE e.post_id = pp.post_id
    )
    ON CONFLICT (post_id, country_shard_id) DO UPDATE
    SET reply_count = GREATEST(c.reply_count + EXCLUDED.reply_count, 0),
        quote_count = GREATEST(c.quote_count + EXCLUDED.quote_count, 0),
        repeat_count = GREATEST(c.repeat_count + EXCLUDED.repeat_count, 0)
    RETURNING c.post_id
), per_parent AS (
    SELECT t.post_id, t.parent_reply_id, sum(t.child_delta)::integer AS child_delta,
        sum(GREATEST(t.child_row_delta, 0))::integer AS child_row_delta
    FROM taken AS t
    WHERE t.parent_reply_id IS NOT NULL
    GROUP BY t.post_id, t.parent_reply_id
    HAVING sum(t.child_delta) <> 0 OR sum(GREATEST(t.child_row_delta, 0)) <> 0
), parent_locks AS MATERIALIZED (
    -- In reply_id order, the order in which the post cleanup locks the reply
    -- rows that it deletes (DeleteHubPostReplyLeaves), so the two cannot
    -- deadlock.
    SELECT r.post_id, r.reply_id
    FROM vetchium.hub_post_replies AS r
    JOIN per_parent AS pr
      ON pr.post_id = r.post_id AND pr.parent_reply_id = r.reply_id
    WHERE r.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY r.post_id, r.reply_id
    FOR NO KEY UPDATE OF r
), parents AS (
    UPDATE vetchium.hub_post_replies AS r
    SET child_count = GREATEST(r.child_count + pr.child_delta, 0),
        child_row_count = r.child_row_count + pr.child_row_delta
    FROM per_parent AS pr
    JOIN parent_locks AS l
      ON l.post_id = pr.post_id AND l.reply_id = pr.parent_reply_id
    WHERE r.post_id = l.post_id
      AND r.reply_id = l.reply_id
    RETURNING r.reply_id
)
SELECT (SELECT count(*) FROM taken)::bigint AS delta_rows,
    ((SELECT count(*) FROM existing) + (SELECT count(*) FROM fresh))::bigint
        AS post_rows,
    (SELECT count(*) FROM parents)::bigint AS parent_rows;

-- Takes up to batch follower deltas and applies their sums in one statement.
-- name: ApplyHubUserCountDeltas :one
WITH picked AS MATERIALIZED (
    SELECT t.delta_id
    FROM vetchium.hub_user_count_deltas AS t
    WHERE t.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY t.delta_id
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
), taken AS (
    DELETE FROM vetchium.hub_user_count_deltas AS d
    USING picked
    WHERE d.delta_id = picked.delta_id
    RETURNING d.hub_user_did, d.follower_delta
), per_user AS (
    SELECT t.hub_user_did, sum(t.follower_delta)::integer AS follower_delta
    FROM taken AS t
    GROUP BY t.hub_user_did
    HAVING sum(t.follower_delta) <> 0
), existing AS (
    UPDATE vetchium.hub_user_counters AS c
    SET follower_count = GREATEST(c.follower_count + pu.follower_delta, 0)
    FROM per_user AS pu
    WHERE c.hub_user_did = pu.hub_user_did
    RETURNING c.hub_user_did
), fresh AS (
    INSERT INTO vetchium.hub_user_counters AS c (hub_user_did, follower_count)
    SELECT pu.hub_user_did, GREATEST(pu.follower_delta, 0)
    FROM per_user AS pu
    JOIN vetchium.hub_users AS u ON u.hub_user_did = pu.hub_user_did
    WHERE NOT EXISTS (
        SELECT 1 FROM vetchium.hub_user_counters AS e
        WHERE e.hub_user_did = pu.hub_user_did
    )
    ON CONFLICT (hub_user_did, country_shard_id) DO UPDATE
    SET follower_count = GREATEST(c.follower_count + EXCLUDED.follower_count, 0)
    RETURNING c.hub_user_did
)
SELECT (SELECT count(*) FROM taken)::bigint AS delta_rows,
    ((SELECT count(*) FROM existing) + (SELECT count(*) FROM fresh))::bigint
        AS user_rows;

-- name: ListHubCountDeltaShards :many
SELECT country_shard_id FROM vetchium.hub_post_count_deltas
UNION
SELECT country_shard_id FROM vetchium.hub_user_count_deltas;
