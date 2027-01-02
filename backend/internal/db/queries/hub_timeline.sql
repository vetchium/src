-- Hub Timeline entries and post fan-out (agent-guides/posts.md, Timeline).
-- The statements change rows only; the caller audits in the same transaction.

-- A direct entry replaces a repeat entry for the same post: it clears the
-- repeater and sets entry_at to the post's created_at (PST-RPT-011). Over a
-- direct entry it changes nothing.
-- name: InsertHubTimelineEntry :execrows
INSERT INTO vetchium.hub_timeline_entries AS e (
    reader_hub_user_did, author_hub_user_did, author_handle,
    author_country_shard_id, post_id, entry_at
)
VALUES (
    sqlc.arg(reader_hub_user_did), sqlc.arg(author_hub_user_did),
    sqlc.arg(author_handle), sqlc.arg(author_country_shard_id),
    sqlc.arg(post_id), sqlc.arg(entry_at)
)
ON CONFLICT (reader_hub_user_did, post_id, country_shard_id) DO UPDATE
SET author_hub_user_did = EXCLUDED.author_hub_user_did,
    author_handle = EXCLUDED.author_handle,
    author_country_shard_id = EXCLUDED.author_country_shard_id,
    repeater_hub_user_did = NULL, repeater_handle = NULL,
    repeater_country_shard_id = NULL, entry_at = EXCLUDED.entry_at
WHERE e.repeater_hub_user_did IS NOT NULL
  AND e.author_hub_user_did = EXCLUDED.author_hub_user_did;

-- The direct entry of one post for every local reader whose copy of the
-- author is pending or following, in one statement (PST-TL-005). The share
-- lock orders the insert against an unfollow or block, which updates the copy
-- and then deletes the author's entries: an unfollow that commits first
-- leaves the row out, one that waits deletes the entry after. A direct entry
-- replaces a repeat entry for the same post (PST-RPT-011) and changes nothing
-- over a direct entry.
-- name: InsertHubTimelineEntriesForReaders :execrows
WITH readers AS (
    SELECT c.local_hub_user_did AS reader_hub_user_did
    FROM vetchium.hub_relationship_copies AS c
    WHERE c.remote_hub_user_did = sqlc.arg(author_hub_user_did)
      AND c.country_shard_id = sqlc.arg(country_shard_id)
      AND c.follow_state IN ('pending', 'following')
    FOR SHARE OF c
)
INSERT INTO vetchium.hub_timeline_entries AS e (
    reader_hub_user_did, author_hub_user_did, author_handle,
    author_country_shard_id, post_id, entry_at
)
SELECT r.reader_hub_user_did, sqlc.arg(author_hub_user_did),
    sqlc.arg(author_handle), sqlc.arg(author_country_shard_id),
    sqlc.arg(post_id), sqlc.arg(entry_at)
FROM readers AS r
ON CONFLICT (reader_hub_user_did, post_id, country_shard_id) DO UPDATE
SET author_hub_user_did = EXCLUDED.author_hub_user_did,
    author_handle = EXCLUDED.author_handle,
    author_country_shard_id = EXCLUDED.author_country_shard_id,
    repeater_hub_user_did = NULL, repeater_handle = NULL,
    repeater_country_shard_id = NULL, entry_at = EXCLUDED.entry_at
WHERE e.repeater_hub_user_did IS NOT NULL
  AND e.author_hub_user_did = EXCLUDED.author_hub_user_did;

-- The repeat entry of a Repeat for every local reader whose copy of the
-- repeater is pending or following, in one statement (PST-RPT-010): the
-- original's post ID and owner, entry_at the Repeat's created_at, and the
-- repeater. It leaves out the owner, a reader who muted or blocked the owner,
-- and a reader the owner blocked (blocked_by_remote). An existing entry of
-- either kind wins: the post counts as seen.
-- name: InsertHubTimelineRepeatEntriesForReaders :execrows
WITH readers AS (
    SELECT c.local_hub_user_did AS reader_hub_user_did
    FROM vetchium.hub_relationship_copies AS c
    WHERE c.remote_hub_user_did = sqlc.arg(repeater_hub_user_did)
      AND c.country_shard_id = sqlc.arg(country_shard_id)
      AND c.follow_state IN ('pending', 'following')
      AND c.local_hub_user_did <> sqlc.arg(author_hub_user_did)
      AND NOT EXISTS (
          SELECT 1
          FROM vetchium.hub_user_mutes AS m
          WHERE m.muter_hub_user_did = c.local_hub_user_did
            AND m.muted_hub_user_did = sqlc.arg(author_hub_user_did)
      )
      AND NOT EXISTS (
          SELECT 1
          FROM vetchium.hub_relationships AS r
          WHERE r.local_hub_user_did = c.local_hub_user_did
            AND r.remote_hub_user_did = sqlc.arg(author_hub_user_did)
            AND r.is_blocked
      )
      AND NOT EXISTS (
          SELECT 1
          FROM vetchium.hub_relationship_copies AS o
          WHERE o.local_hub_user_did = c.local_hub_user_did
            AND o.remote_hub_user_did = sqlc.arg(author_hub_user_did)
            AND o.blocked_by_remote
      )
    FOR SHARE OF c
)
INSERT INTO vetchium.hub_timeline_entries (
    reader_hub_user_did, author_hub_user_did, author_handle,
    author_country_shard_id, post_id, entry_at, repeater_hub_user_did,
    repeater_handle, repeater_country_shard_id
)
SELECT r.reader_hub_user_did, sqlc.arg(author_hub_user_did),
    sqlc.arg(author_handle), sqlc.arg(author_country_shard_id),
    sqlc.arg(post_id), sqlc.arg(entry_at), sqlc.arg(repeater_hub_user_did),
    sqlc.arg(repeater_handle), sqlc.arg(repeater_country_shard_id)
FROM readers AS r
ON CONFLICT (reader_hub_user_did, post_id, country_shard_id) DO NOTHING;

-- The follow backfill: one author's posts for one reader (PST-FOL-006).
-- name: InsertHubTimelineEntries :execrows
INSERT INTO vetchium.hub_timeline_entries (
    reader_hub_user_did, author_hub_user_did, author_handle,
    author_country_shard_id, post_id, entry_at
)
SELECT sqlc.arg(reader_hub_user_did), sqlc.arg(author_hub_user_did),
    sqlc.arg(author_handle), sqlc.arg(author_country_shard_id), p.post_id,
    c.entry_at
FROM unnest(sqlc.arg(post_ids)::text[]) WITH ORDINALITY AS p (post_id, position)
JOIN unnest(sqlc.arg(entry_ats)::timestamptz[])
    WITH ORDINALITY AS c (entry_at, position)
    ON c.position = p.position
ON CONFLICT (reader_hub_user_did, post_id, country_shard_id) DO UPDATE
SET author_hub_user_did = EXCLUDED.author_hub_user_did,
    author_handle = EXCLUDED.author_handle,
    author_country_shard_id = EXCLUDED.author_country_shard_id,
    repeater_hub_user_did = NULL, repeater_handle = NULL,
    repeater_country_shard_id = NULL, entry_at = EXCLUDED.entry_at
WHERE vetchium.hub_timeline_entries.repeater_hub_user_did IS NOT NULL
  AND vetchium.hub_timeline_entries.author_hub_user_did
      = EXCLUDED.author_hub_user_did;

-- Readers with more than `keep` entries after `after_reader`, in reader order,
-- found by one ordered index-only pass that stops at page_limit hits. A reader
-- has one number, so reader order alone is a complete keyset (PST-TL-008).
-- name: ListOverLimitHubTimelineReaders :many
SELECT e.reader_hub_user_did, e.country_shard_id
FROM vetchium.hub_timeline_entries AS e
WHERE e.reader_hub_user_did > sqlc.arg(after_reader)::uuid
GROUP BY e.reader_hub_user_did, e.country_shard_id
HAVING count(*) > sqlc.arg(keep)::int
ORDER BY e.reader_hub_user_did
LIMIT sqlc.arg(page_limit)::int;

-- Deletes up to `batch` of the reader's entries beyond the newest `keep`
-- (PST-TL-008).
-- name: DeleteHubTimelineEntriesBeyondNewest :execrows
DELETE FROM vetchium.hub_timeline_entries AS e
USING (
    SELECT t.post_id
    FROM vetchium.hub_timeline_entries AS t
    WHERE t.reader_hub_user_did = sqlc.arg(reader_hub_user_did)
    ORDER BY t.entry_at DESC, t.post_id DESC
    OFFSET sqlc.arg(keep)::int
    LIMIT sqlc.arg(batch)::int
) AS doomed
WHERE e.reader_hub_user_did = sqlc.arg(reader_hub_user_did)
  AND e.post_id = doomed.post_id;

-- Deletes the entries that came through the other user: direct entries of
-- that author and repeat entries of that repeater. A repeat entry of the
-- user's post that a third user repeated stays (PST-TL-007).
-- name: DeleteHubTimelineEntriesByAuthor :execrows
DELETE FROM vetchium.hub_timeline_entries AS e
WHERE e.reader_hub_user_did = sqlc.arg(reader_hub_user_did)
  AND (
        (e.author_hub_user_did = sqlc.arg(author_hub_user_did)
            AND e.repeater_hub_user_did IS NULL)
        OR e.repeater_hub_user_did = sqlc.arg(author_hub_user_did)
    );

-- The reader's entries, newest first (PST-TL-001). The caller passes one more
-- than the page size to learn whether another page exists. The entry of a
-- suspended user's Repeat is left out (MOD-USR-003); a suspended author's post
-- is left out by its read.
-- name: ListHubTimelineEntries :many
SELECT e.author_hub_user_did, e.author_handle, e.author_country_shard_id,
    e.post_id, e.entry_at, e.repeater_hub_user_did, e.repeater_handle,
    e.repeater_country_shard_id
FROM vetchium.hub_timeline_entries AS e
WHERE e.reader_hub_user_did = sqlc.arg(reader_hub_user_did)
  AND NOT EXISTS (
      SELECT 1 FROM vetchium.hub_suspended_accounts AS s
      WHERE s.hub_user_did = e.repeater_hub_user_did
        AND s.country_shard_id = e.country_shard_id AND s.suspended
  )
  AND (
        sqlc.narg(before_created_at)::timestamptz IS NULL
        OR (e.entry_at, e.post_id) < (
            sqlc.narg(before_created_at)::timestamptz,
            sqlc.narg(before_post_id)::text COLLATE "C"
        )
    )
ORDER BY e.entry_at DESC, e.post_id DESC
LIMIT sqlc.arg(page_limit);

-- name: DeleteOldHubTimelineEntries :execrows
WITH doomed AS (
    SELECT e.reader_hub_user_did, e.post_id
    FROM vetchium.hub_timeline_entries AS e
    WHERE e.entry_at < sqlc.arg(before)::timestamptz
    AND e.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY e.entry_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
)
DELETE FROM vetchium.hub_timeline_entries AS e
USING doomed
WHERE e.reader_hub_user_did = doomed.reader_hub_user_did
  AND e.post_id = doomed.post_id
  AND e.country_shard_id = sqlc.arg(country_shard_id);

-- name: DeleteOldHubFollowLog :execrows
WITH picked AS MATERIALIZED (
    SELECT o.follow_log_id
    FROM vetchium.hub_follow_log AS o
    WHERE o.followed_at < sqlc.arg(before)::timestamptz
    AND o.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY o.followed_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
)
DELETE FROM vetchium.hub_follow_log AS l
USING picked
WHERE l.follow_log_id = picked.follow_log_id;

-- Posts whose fan-out is pending (PST-TL-003): the oldest oldest_limit, then
-- the newest newest_limit of the rest, so a backlog of one account's posts
-- never holds back the newer posts of other authors. These are candidates:
-- ClaimHubPostFanout takes each one in its own transaction.
-- name: ListHubPostsToFanOut :many
WITH oldest AS (
    SELECT o.post_id
    FROM vetchium.hub_post_fanouts AS o
    WHERE o.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY o.created_at, o.post_id
    LIMIT sqlc.arg(oldest_limit)::int
), newest AS (
    SELECT n.post_id
    FROM vetchium.hub_post_fanouts AS n
    WHERE n.post_id NOT IN (SELECT oldest.post_id FROM oldest)
    AND n.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY n.created_at DESC, n.post_id DESC
    LIMIT sqlc.arg(newest_limit)::int
)
SELECT p.post_id, p.author_hub_user_did, u.handle AS author_handle, p.state,
    p.version, p.created_at, p.kind, p.quote_owner_did,
    p.quote_owner_address, p.quote_owner_country_shard_id, p.quote_target_id
FROM vetchium.hub_post_fanouts AS f
JOIN vetchium.hub_posts AS p ON p.post_id = f.post_id
JOIN vetchium.hub_users AS u ON u.hub_user_did = p.author_hub_user_did
WHERE f.post_id IN (
    SELECT oldest.post_id FROM oldest
    UNION ALL
    SELECT newest.post_id FROM newest
)
  AND f.country_shard_id = sqlc.arg(country_shard_id)
ORDER BY f.created_at, f.post_id;

-- The lock is on the progress row only and keeps two workers off one post;
-- hub_posts is read without a lock. No row means that another worker has the
-- post or finished it.
-- name: ClaimHubPostFanout :one
SELECT p.post_id, p.author_hub_user_did, u.handle AS author_handle, p.state,
    p.version, p.created_at, p.kind, p.quote_owner_did,
    p.quote_owner_address, p.quote_owner_country_shard_id, p.quote_target_id
FROM vetchium.hub_post_fanouts AS f
JOIN vetchium.hub_posts AS p ON p.post_id = f.post_id
JOIN vetchium.hub_users AS u ON u.hub_user_did = p.author_hub_user_did
WHERE f.post_id = sqlc.arg(post_id)
  AND f.country_shard_id = sqlc.arg(country_shard_id)
FOR UPDATE OF f SKIP LOCKED;

-- The distinct numbers of the author's followers (PST-TL-003), found by
-- skipping from one number to the next in hub_relationships_followers_idx, so
-- the cost follows the number of numbers and not of followers.
-- name: ListHubFollowerShards :many
WITH RECURSIVE numbers AS (
    (
        SELECT r.remote_country_shard_id
        FROM vetchium.hub_relationships AS r
        WHERE r.local_hub_user_did = sqlc.arg(local_hub_user_did)
          AND r.is_follower
        ORDER BY r.remote_country_shard_id
        LIMIT 1
    )
    UNION ALL
    SELECT (
        SELECT r.remote_country_shard_id
        FROM vetchium.hub_relationships AS r
        WHERE r.local_hub_user_did = sqlc.arg(local_hub_user_did)
          AND r.is_follower
          AND r.remote_country_shard_id > n.remote_country_shard_id
        ORDER BY r.remote_country_shard_id
        LIMIT 1
    )
    FROM numbers AS n
    WHERE n.remote_country_shard_id IS NOT NULL
)
SELECT n.remote_country_shard_id::integer AS follower_country_shard_id
FROM numbers AS n
WHERE n.remote_country_shard_id IS NOT NULL
ORDER BY n.remote_country_shard_id;

-- Ends the fan-out of posts, whether it finished or the post is no longer
-- live.
-- name: DeleteHubPostFanouts :execrows
DELETE FROM vetchium.hub_post_fanouts
WHERE post_id = ANY(sqlc.arg(post_ids)::text[]);

-- The database clock, so the trim job and the stored timestamps use one clock
-- (PST-TL-008).
-- name: GetHubTimelineCutoffs :one
SELECT (now() - interval '90 days')::timestamptz AS entries_before,
    (now() - interval '24 hours')::timestamptz AS follow_log_before;

-- name: ListHubPostFanoutShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.hub_post_fanouts;

-- name: ListOldHubTimelineEntryShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.hub_timeline_entries
WHERE entry_at < sqlc.arg(before)::timestamptz;

-- name: ListOldHubFollowLogShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.hub_follow_log
WHERE followed_at < sqlc.arg(before)::timestamptz;
