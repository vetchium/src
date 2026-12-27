-- Hub follows and relationship copies (agent-guides/posts.md, Relationships
-- and Follows). hub_relationships is the authority for one pair in the local
-- user's tenant; hub_relationship_copies is the local user's own view. A query
-- here always runs beside an audited statement (a federation hook, a handler,
-- a worker job), so none carries an audit CTE; the caller writes the event.
-- A lock row is created only by a caller that goes on to change it, because a
-- row insert without an audit event is refused at commit.

-- name: EnsureHubRelationship :exec
INSERT INTO vetchium.hub_relationships (
    local_hub_user_did, remote_hub_user_did, remote_handle, remote_tenant_id
)
VALUES (
    sqlc.arg(local_hub_user_did), sqlc.arg(remote_hub_user_did),
    sqlc.arg(remote_handle), sqlc.arg(remote_tenant_id)
)
ON CONFLICT (local_hub_user_did, remote_hub_user_did, country_shard_id) DO NOTHING;

-- Reads, without a lock, whether the user is active. A follow takes the
-- per-user advisory lock instead of the user's row, so two users who follow
-- each other never wait for each other's row.
-- name: HubUserIsActive :one
SELECT EXISTS (
    SELECT 1
    FROM vetchium.hub_users AS u
    WHERE u.hub_user_did = sqlc.arg(hub_user_did)
      AND u.hub_user_state = 'active'
)::boolean AS is_active;

-- Locks the pair's relationship row (PST-REL-002); no row when none exists.
-- name: LockHubRelationship :one
SELECT r.local_hub_user_did, r.remote_hub_user_did, r.remote_handle,
    r.remote_tenant_id, r.is_follower, r.followed_at, r.follower_seq,
    r.is_blocked, r.blocked_at, r.version
FROM vetchium.hub_relationships AS r
WHERE r.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND r.remote_hub_user_did = sqlc.arg(remote_hub_user_did)
FOR UPDATE;

-- Applies a follow of the remote user to the local user and refreshes the
-- remote user's handle and routing hint, which an earlier unfollow event may
-- have left empty. A sequence at or below follower_seq, or a blocked row,
-- changes nothing.
-- name: SetHubFollower :one
WITH prev AS (
    SELECT r.is_follower
    FROM vetchium.hub_relationships AS r
    WHERE r.local_hub_user_did = sqlc.arg(local_hub_user_did)
      AND r.remote_hub_user_did = sqlc.arg(remote_hub_user_did)
), changed AS (
    UPDATE vetchium.hub_relationships AS r
    SET is_follower = true,
        followed_at = CASE WHEN r.is_follower THEN r.followed_at ELSE now() END,
        follower_seq = sqlc.arg(follower_seq),
        remote_handle = sqlc.arg(remote_handle),
        remote_tenant_id = sqlc.arg(remote_tenant_id),
        remote_country_shard_id = sqlc.arg(remote_country_shard_id)
    WHERE r.local_hub_user_did = sqlc.arg(local_hub_user_did)
      AND r.remote_hub_user_did = sqlc.arg(remote_hub_user_did)
      AND NOT r.is_blocked
      AND r.follower_seq < sqlc.arg(follower_seq)
    RETURNING r.remote_hub_user_did
)
SELECT (SELECT count(*) FROM changed)::bigint AS updated_rows,
    ((SELECT count(*) FROM changed) > 0
        AND NOT COALESCE((SELECT bool_or(prev.is_follower) FROM prev), false)
    )::boolean AS became_follower;

-- Applies an unfollow. A sequence at or below follower_seq changes nothing.
-- name: ClearHubFollower :one
WITH prev AS (
    SELECT r.is_follower
    FROM vetchium.hub_relationships AS r
    WHERE r.local_hub_user_did = sqlc.arg(local_hub_user_did)
      AND r.remote_hub_user_did = sqlc.arg(remote_hub_user_did)
), changed AS (
    UPDATE vetchium.hub_relationships AS r
    SET is_follower = false, followed_at = NULL,
        follower_seq = sqlc.arg(follower_seq)
    WHERE r.local_hub_user_did = sqlc.arg(local_hub_user_did)
      AND r.remote_hub_user_did = sqlc.arg(remote_hub_user_did)
      AND r.follower_seq < sqlc.arg(follower_seq)
    RETURNING r.remote_hub_user_did
)
SELECT (SELECT count(*) FROM changed)::bigint AS updated_rows,
    ((SELECT count(*) FROM changed) > 0
        AND COALESCE((SELECT bool_or(prev.is_follower) FROM prev), false)
    )::boolean AS was_follower;

-- Records one follow or follow end at this user's tenant; the count job
-- applies it to hub_user_counters (PST-FOL-010).
-- name: InsertHubFollowerDelta :exec
INSERT INTO vetchium.hub_user_count_deltas (hub_user_did, follower_delta)
VALUES (sqlc.arg(hub_user_did), sqlc.arg(delta)::integer);

-- name: GetHubFollowerCount :one
SELECT COALESCE(c.follower_count, 0)::integer AS follower_count
FROM vetchium.hub_users AS u
LEFT JOIN vetchium.hub_user_counters AS c ON c.hub_user_did = u.hub_user_did
WHERE u.hub_user_did = sqlc.arg(hub_user_did);

-- Creates the copy, or refreshes the routing hint of an existing one when the
-- caller knows a different current tenant (the followed user moved), so a
-- backfilled Timeline entry never carries a stale hint.
-- name: EnsureHubRelationshipCopy :exec
INSERT INTO vetchium.hub_relationship_copies AS c (
    local_hub_user_did, remote_hub_user_did, remote_handle, remote_tenant_id
)
VALUES (
    sqlc.arg(local_hub_user_did), sqlc.arg(remote_hub_user_did),
    sqlc.arg(remote_handle), sqlc.arg(remote_tenant_id)
)
ON CONFLICT (local_hub_user_did, remote_hub_user_did, country_shard_id) DO UPDATE
SET remote_tenant_id = excluded.remote_tenant_id
WHERE excluded.remote_tenant_id <> ''
  AND c.remote_tenant_id IS DISTINCT FROM excluded.remote_tenant_id;

-- Locks the local user's copy; no row when none exists.
-- name: LockHubRelationshipCopy :one
SELECT c.local_hub_user_did, c.remote_hub_user_did, c.remote_handle,
    c.remote_tenant_id, c.follow_state, c.follow_seq, c.followed_at,
    c.blocked_by_remote
FROM vetchium.hub_relationship_copies AS c
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.remote_hub_user_did = sqlc.arg(remote_hub_user_did)
FOR UPDATE;

-- Sets the follow fields of a locked copy. followed_at is set exactly for
-- pending and following (the table check).
-- name: SetHubRelationshipCopyFollow :exec
UPDATE vetchium.hub_relationship_copies AS c
SET follow_state = sqlc.arg(follow_state)::vetchium.hub_follow_state,
    follow_seq = sqlc.arg(follow_seq),
    followed_at = sqlc.narg(followed_at)::timestamptz
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.remote_hub_user_did = sqlc.arg(remote_hub_user_did);

-- Moves a copy that is still pending with this follow_seq to the answered
-- state (PST-FOL-006). Rows changed is zero when the copy moved on. It never
-- sets blocked_by_remote: only the versioned hub-relationship-changed event
-- does, so a stored refusal cannot overtake a later unblock. follower_seq is
-- the authority's sequence; the copy never falls below it.
-- name: SettleHubFollow :execrows
UPDATE vetchium.hub_relationship_copies AS c
SET follow_state = sqlc.arg(follow_state)::vetchium.hub_follow_state,
    follow_seq = GREATEST(c.follow_seq, sqlc.arg(follower_seq)::bigint),
    followed_at = CASE
        WHEN sqlc.arg(follow_state)::vetchium.hub_follow_state = 'following'
            THEN c.followed_at
        ELSE NULL
    END
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.remote_hub_user_did = sqlc.arg(remote_hub_user_did)
  AND c.follow_state = 'pending'
  AND c.follow_seq = sqlc.arg(follow_seq);

-- Pending copies past the 30-day operation life, oldest first, for the
-- reap-hub-pending-follows job (PST-FOL-014). The job rechecks each one.
-- name: ListExpiredPendingHubFollows :many
SELECT c.local_hub_user_did, c.remote_hub_user_did, c.country_shard_id
FROM vetchium.hub_relationship_copies AS c
WHERE c.follow_state = 'pending'
  AND c.followed_at < now() - interval '30 days'
  AND c.country_shard_id = sqlc.arg(country_shard_id)
ORDER BY c.followed_at, c.local_hub_user_did, c.remote_hub_user_did
LIMIT sqlc.arg(page_limit);

-- Ends one still-pending copy past its life as an unfollow does (PST-FOL-007)
-- and returns the new follow_seq; no row when the copy moved on.
-- name: ExpirePendingHubFollow :one
UPDATE vetchium.hub_relationship_copies AS c
SET follow_state = 'none', follow_seq = c.follow_seq + 1, followed_at = NULL
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.remote_hub_user_did = sqlc.arg(remote_hub_user_did)
  AND c.follow_state = 'pending'
  AND c.followed_at < now() - interval '30 days'
RETURNING c.follow_seq;

-- Stores the outcome of hub-relationship-changed on the local user's copy
-- (PST-REL-006). The caller holds the copy lock and chose follow_state and
-- follow_seq (hubfollows.RelationshipTransition). followed_at is cleared
-- unless the state is pending or following (the table check).
-- name: ApplyHubRelationshipChanged :exec
INSERT INTO vetchium.hub_relationship_copies AS c (
    local_hub_user_did, remote_hub_user_did, remote_handle, remote_tenant_id,
    blocked_by_remote, follow_state, follow_seq, followed_at
)
VALUES (
    sqlc.arg(local_hub_user_did), sqlc.arg(remote_hub_user_did),
    sqlc.arg(remote_handle), sqlc.arg(remote_tenant_id),
    sqlc.arg(blocked)::boolean,
    sqlc.arg(follow_state)::vetchium.hub_follow_state, sqlc.arg(follow_seq),
    CASE
        WHEN sqlc.arg(follow_state)::vetchium.hub_follow_state
            IN ('pending', 'following') THEN now()
    END
)
ON CONFLICT (local_hub_user_did, remote_hub_user_did, country_shard_id) DO UPDATE
SET remote_handle = excluded.remote_handle,
    remote_tenant_id = excluded.remote_tenant_id,
    blocked_by_remote = excluded.blocked_by_remote,
    follow_state = excluded.follow_state,
    follow_seq = excluded.follow_seq,
    followed_at = CASE
        WHEN excluded.follow_state IN ('pending', 'following') THEN c.followed_at
        ELSE NULL
    END;

-- name: GetHubRelationshipCopy :one
SELECT c.local_hub_user_did, c.remote_hub_user_did, c.remote_handle,
    c.remote_tenant_id, c.follow_state, c.follow_seq, c.followed_at,
    c.blocked_by_remote
FROM vetchium.hub_relationship_copies AS c
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.remote_hub_user_did = sqlc.arg(remote_hub_user_did);

-- The users among the candidates who blocked the local user, from the local
-- user's copies (PST-REL-008).
-- name: HubBlockedByAny :many
SELECT c.remote_hub_user_did
FROM vetchium.hub_relationship_copies AS c
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.blocked_by_remote
  AND c.remote_hub_user_did = ANY(sqlc.arg(candidate_dids)::uuid[]);

-- The same by permanent handle, for a page of posts that names owners by
-- handle (PST-REL-008).
-- name: HubBlockedByHandles :many
SELECT c.remote_handle
FROM vetchium.hub_relationship_copies AS c
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.blocked_by_remote
  AND c.remote_handle = ANY(sqlc.arg(handles)::text[]);

-- Finds a followed user by the permanent handle the copy stored, so an
-- unfollow needs no directory (PST-REL-010).
-- name: GetHubRelationshipCopyByHandle :one
SELECT c.remote_hub_user_did
FROM vetchium.hub_relationship_copies AS c
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.remote_handle = sqlc.arg(remote_handle);

-- name: CountHubFollowing :one
SELECT count(*)::integer AS following_count
FROM vetchium.hub_relationship_copies AS c
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.follow_state IN ('pending', 'following');

-- name: CountHubFollowLogSince :one
SELECT count(*)::bigint AS follow_count
FROM vetchium.hub_follow_log AS l
WHERE l.hub_user_did = sqlc.arg(hub_user_did)
  AND l.followed_at > sqlc.arg(since)::timestamptz;

-- name: InsertHubFollowLog :exec
INSERT INTO vetchium.hub_follow_log (hub_user_did)
VALUES (sqlc.arg(hub_user_did));

-- The local user's follows, newest first (PST-FOL-012).
-- name: ListHubFollowing :many
SELECT c.remote_hub_user_did, c.remote_handle, c.remote_tenant_id,
    c.follow_state, c.followed_at
FROM vetchium.hub_relationship_copies AS c
WHERE c.local_hub_user_did = sqlc.arg(local_hub_user_did)
  AND c.follow_state IN ('pending', 'following')
  AND (
        sqlc.narg(before_followed_at)::timestamptz IS NULL
        OR (c.followed_at, c.remote_hub_user_did) < (
            sqlc.narg(before_followed_at)::timestamptz,
            sqlc.narg(before_remote_hub_user_did)::uuid
        )
    )
ORDER BY c.followed_at DESC, c.remote_hub_user_did DESC
LIMIT sqlc.arg(page_limit);

-- The author's latest live posts and quote posts, newest first (PST-FOL-005).
-- name: ListHubLatestLivePosts :many
SELECT p.post_id, p.created_at
FROM vetchium.hub_posts AS p
WHERE p.author_hub_user_did = sqlc.arg(author_hub_user_did)
  AND p.kind <> 'repeat'
  AND p.state = 'live'
ORDER BY p.created_at DESC, p.post_id DESC
LIMIT sqlc.arg(page_limit);

-- The reap-hub-relationships job (PST-REL-015). It removes the remote user's
-- handle and routing hint from the local tenant once a pair has been idle for
-- the 30-day life of a follow command. It never deletes a row: the row keeps
-- its DID, version, and follower_seq. A new row would restart those counters
-- while the other tenant's watermarks keep the old ones, so the other tenant
-- would drop the next block or unfollow as superseded.
-- name: ScrubIdleHubRelationships :execrows
WITH doomed AS (
    SELECT r.local_hub_user_did, r.remote_hub_user_did
    FROM vetchium.hub_relationships AS r
    WHERE NOT r.is_follower AND NOT r.is_blocked
      AND r.remote_handle <> ''
      AND r.updated_at < now() - interval '30 days'
      AND r.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY r.updated_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
)
UPDATE vetchium.hub_relationships AS r
SET remote_handle = '', remote_tenant_id = '', remote_country_shard_id = 0
FROM doomed
WHERE r.local_hub_user_did = doomed.local_hub_user_did
  AND r.remote_hub_user_did = doomed.remote_hub_user_did
  AND r.country_shard_id = sqlc.arg(country_shard_id);

-- Deletes idle copies (PST-REL-015). A copy that is gone restarts follow_seq
-- at 0, so a new follow can reuse a sequence that a late hub-follow-ended
-- event then ends. A copy therefore stays while an event of that kind for the
-- pair is undelivered (an outbox event never expires) or a hub-follow-set
-- operation for the pair is pending. An operation counts for a day after it
-- expires: an attempt that began before the expiry may still answer, and a
-- late settle must not meet a new follow that reuses its sequence.
-- name: DeleteIdleHubRelationshipCopies :execrows
WITH doomed AS (
    SELECT c.local_hub_user_did, c.remote_hub_user_did
    FROM vetchium.hub_relationship_copies AS c
    WHERE c.follow_state IN ('none', 'rejected') AND NOT c.blocked_by_remote
      AND c.updated_at < now() - interval '30 days'
      AND c.country_shard_id = sqlc.arg(country_shard_id)
      AND NOT EXISTS (
          SELECT 1
          FROM vetchium.federation_outbox AS o
          WHERE o.kind = 'hub-follow-ended'
            AND o.destination_principal_did = c.remote_hub_user_did
            AND o.aggregate_id = c.local_hub_user_did::text
            AND o.failed_at IS NULL
      )
      AND NOT EXISTS (
          SELECT 1
          FROM vetchium.federation_operations AS p
          WHERE p.kind = 'hub-follow-set'
            AND p.aggregate_id = c.local_hub_user_did::text
            AND p.authority_principal_did = c.remote_hub_user_did
            AND p.state = 'pending'
            AND p.expires_at > now() - interval '1 day'
      )
    ORDER BY c.updated_at
    LIMIT sqlc.arg(batch)::int
    FOR UPDATE SKIP LOCKED
)
DELETE FROM vetchium.hub_relationship_copies AS c
USING doomed
WHERE c.local_hub_user_did = doomed.local_hub_user_did
  AND c.remote_hub_user_did = doomed.remote_hub_user_did
  AND c.country_shard_id = sqlc.arg(country_shard_id);

-- name: ListIdleHubRelationshipCopyShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.hub_relationship_copies
WHERE follow_state IN ('none', 'rejected') AND NOT blocked_by_remote
  AND updated_at < now() - interval '30 days';

-- name: ListIdleHubRelationshipShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.hub_relationships
WHERE NOT is_follower AND NOT is_blocked
  AND remote_handle <> ''
  AND updated_at < now() - interval '30 days';

-- name: ListExpiredPendingHubFollowShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.hub_relationship_copies
WHERE follow_state = 'pending'
  AND followed_at < now() - interval '30 days';
