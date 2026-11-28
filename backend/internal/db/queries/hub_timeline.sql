-- Hub Timeline entries and post fan-out (agent-guides/posts.md, Timeline).
-- The statements change rows only; the caller audits in the same transaction.

-- name: InsertHubTimelineEntry :execrows
INSERT INTO vetchium.hub_timeline_entries (
    reader_hub_user_did, author_hub_user_did, author_handle, author_tenant_id,
    post_id, post_created_at
)
VALUES (
    sqlc.arg(reader_hub_user_did), sqlc.arg(author_hub_user_did),
    sqlc.arg(author_handle), sqlc.arg(author_tenant_id), sqlc.arg(post_id),
    sqlc.arg(post_created_at)
)
ON CONFLICT (reader_hub_user_did, post_id) DO NOTHING;

-- The follow backfill: one author's posts for one reader (PST-FOL-006).
-- name: InsertHubTimelineEntries :execrows
INSERT INTO vetchium.hub_timeline_entries (
    reader_hub_user_did, author_hub_user_did, author_handle, author_tenant_id,
    post_id, post_created_at
)
SELECT sqlc.arg(reader_hub_user_did), sqlc.arg(author_hub_user_did),
    sqlc.arg(author_handle), sqlc.arg(author_tenant_id), p.post_id,
    c.post_created_at
FROM unnest(sqlc.arg(post_ids)::text[]) WITH ORDINALITY AS p (post_id, position)
JOIN unnest(sqlc.arg(post_created_ats)::timestamptz[])
    WITH ORDINALITY AS c (post_created_at, position)
    ON c.position = p.position
ON CONFLICT (reader_hub_user_did, post_id) DO NOTHING;

-- Deletes the reader's entries beyond the newest `keep` (PST-TL-005).
-- name: TrimHubTimeline :execrows
DELETE FROM vetchium.hub_timeline_entries AS e
USING (
    SELECT t.post_id
    FROM vetchium.hub_timeline_entries AS t
    WHERE t.reader_hub_user_did = sqlc.arg(reader_hub_user_did)
    ORDER BY t.post_created_at DESC, t.post_id DESC
    OFFSET sqlc.arg(keep)::int
) AS doomed
WHERE e.reader_hub_user_did = sqlc.arg(reader_hub_user_did)
  AND e.post_id = doomed.post_id;

-- name: DeleteHubTimelineEntriesByAuthor :execrows
DELETE FROM vetchium.hub_timeline_entries AS e
WHERE e.reader_hub_user_did = sqlc.arg(reader_hub_user_did)
  AND e.author_hub_user_did = sqlc.arg(author_hub_user_did);

-- The reader's entries, newest first (PST-TL-001). The caller passes one more
-- than the page size to learn whether another page exists.
-- name: ListHubTimelineEntries :many
SELECT e.author_hub_user_did, e.author_handle, e.author_tenant_id, e.post_id,
    e.post_created_at
FROM vetchium.hub_timeline_entries AS e
WHERE e.reader_hub_user_did = sqlc.arg(reader_hub_user_did)
  AND (
        sqlc.narg(before_created_at)::timestamptz IS NULL
        OR (e.post_created_at, e.post_id) < (
            sqlc.narg(before_created_at)::timestamptz,
            sqlc.narg(before_post_id)::text COLLATE "C"
        )
    )
ORDER BY e.post_created_at DESC, e.post_id DESC
LIMIT sqlc.arg(page_limit);

-- name: DeleteOldHubTimelineEntries :execrows
WITH doomed AS (
    SELECT e.reader_hub_user_did, e.post_id
    FROM vetchium.hub_timeline_entries AS e
    WHERE e.post_created_at < sqlc.arg(before)::timestamptz
    ORDER BY e.post_created_at, e.reader_hub_user_did, e.post_id
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
)
DELETE FROM vetchium.hub_timeline_entries AS e
USING doomed
WHERE e.reader_hub_user_did = doomed.reader_hub_user_did
  AND e.post_id = doomed.post_id;

-- name: DeleteOldHubFollowLog :execrows
DELETE FROM vetchium.hub_follow_log AS l
WHERE l.ctid IN (
    SELECT o.ctid
    FROM vetchium.hub_follow_log AS o
    WHERE o.followed_at < sqlc.arg(before)::timestamptz
    ORDER BY o.followed_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
);

-- Posts whose fan-out is pending, oldest first (PST-TL-003). The lock keeps
-- two workers off one post.
-- name: ListHubPostsToFanOut :many
SELECT p.post_id, p.author_hub_user_did, u.handle AS author_handle, p.state,
    p.version, p.created_at, p.fanout_cursor
FROM vetchium.hub_posts AS p
JOIN vetchium.hub_users AS u ON u.hub_user_did = p.author_hub_user_did
WHERE p.fanout_done_at IS NULL
ORDER BY p.created_at, p.post_id
LIMIT sqlc.arg(page_limit)
FOR UPDATE OF p SKIP LOCKED;

-- The author's followers after the cursor, by DID (PST-TL-003).
-- name: ListHubFollowersAfter :many
SELECT r.remote_hub_user_did, r.remote_tenant_id
FROM vetchium.hub_relationships AS r
WHERE r.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND r.is_follower
  AND (
        sqlc.narg(after_hub_user_did)::uuid IS NULL
        OR r.remote_hub_user_did > sqlc.narg(after_hub_user_did)::uuid
    )
ORDER BY r.remote_hub_user_did
LIMIT sqlc.arg(page_limit);

-- name: SetHubPostFanoutCursor :exec
UPDATE vetchium.hub_posts
SET fanout_cursor = sqlc.arg(fanout_cursor)
WHERE post_id = sqlc.arg(post_id);

-- name: MarkHubPostFanoutDone :exec
UPDATE vetchium.hub_posts
SET fanout_done_at = now()
WHERE post_id = sqlc.arg(post_id);

-- The database clock, so the trim job and the stored timestamps use one clock
-- (PST-TL-008).
-- name: GetHubTimelineCutoffs :one
SELECT (now() - interval '90 days')::timestamptz AS entries_before,
    (now() - interval '24 hours')::timestamptz AS follow_log_before;
