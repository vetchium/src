-- One page of user search (PST-SRC-003, PST-SRC-004). The patterns arrive
-- with `%`, `_`, and `\` already escaped by the caller, so a query matches
-- only itself. `prefix_rank` is 0 when the display name, handle, or active
-- alias starts with the query, else 1. The caller asks for one row more than
-- it shows to learn whether more follow.
-- name: SearchHubUsers :many
SELECT page.hub_user_did, page.handle, page.profile_alias,
    page.display_name, page.sort_name, page.prefix_rank,
    picture.object_id AS picture_object_id
FROM (
    SELECT u.hub_user_did, u.handle, u.profile_alias, u.display_name,
        lower(u.display_name) AS sort_name,
        (CASE
            WHEN lower(u.display_name) LIKE lower(sqlc.arg(prefix_pattern)::text)
                    ESCAPE '\'
                OR u.handle LIKE lower(sqlc.arg(prefix_pattern)::text)
                    ESCAPE '\'
                OR lower(u.profile_alias) LIKE lower(sqlc.arg(prefix_pattern)::text)
                    ESCAPE '\'
                THEN 0
            ELSE 1
        END)::int AS prefix_rank
    FROM vetchium.hub_users AS u
    WHERE u.hub_user_state = 'active'
      AND u.hub_user_did <> sqlc.arg(viewer_hub_user_did)::uuid
      AND (
            lower(u.display_name) LIKE lower(sqlc.arg(contains_pattern)::text)
                ESCAPE '\'
            OR u.handle LIKE lower(sqlc.arg(contains_pattern)::text)
                ESCAPE '\'
            OR lower(u.profile_alias) LIKE lower(sqlc.arg(contains_pattern)::text)
                ESCAPE '\'
      )
) AS page
LEFT JOIN LATERAL (
    SELECT p.object_id
    FROM vetchium.hub_profile_picture_objects AS p
    WHERE p.hub_user_did = page.hub_user_did AND p.state = 'active'
) AS picture ON true
WHERE (
        sqlc.narg(after_prefix_rank)::int IS NULL
        OR (page.prefix_rank, page.sort_name, page.handle) > (
            sqlc.narg(after_prefix_rank)::int,
            sqlc.narg(after_sort_name)::text,
            sqlc.narg(after_handle)::text
        )
    )
ORDER BY page.prefix_rank, page.sort_name, page.handle
LIMIT sqlc.arg(page_limit)::int;

-- The viewer's relationship to each candidate, from the viewer's own tenant
-- in one statement (PST-REL-008, PST-REL-009). A candidate with no copy has
-- follow state `none`; the caller reads `rejected` as `none`.
-- name: GetHubRelationshipStatesByDIDs :many
SELECT candidate.did::uuid AS remote_hub_user_did,
    COALESCE(c.follow_state, 'none')::vetchium.hub_follow_state AS follow_state,
    COALESCE(c.blocked_by_remote, false)::boolean AS blocked_by_them,
    EXISTS (
        SELECT 1
        FROM vetchium.hub_relationships AS r
        WHERE r.local_hub_user_did = sqlc.arg(viewer_hub_user_did)::uuid
          AND r.remote_hub_user_did = candidate.did
          AND r.is_blocked
    ) AS blocked,
    EXISTS (
        SELECT 1
        FROM vetchium.hub_user_mutes AS m
        WHERE m.muter_hub_user_did = sqlc.arg(viewer_hub_user_did)::uuid
          AND m.muted_hub_user_did = candidate.did
    ) AS muted
FROM unnest(sqlc.arg(candidate_dids)::uuid[]) AS candidate (did)
LEFT JOIN vetchium.hub_relationship_copies AS c
    ON c.local_hub_user_did = sqlc.arg(viewer_hub_user_did)::uuid
   AND c.remote_hub_user_did = candidate.did;
