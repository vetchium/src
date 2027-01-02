-- Applied only for an event newer than the inbox watermark, so the row always
-- reflects the newest change of the application.
-- name: UpsertHubApplicationProjection :exec
INSERT INTO vetchium.hub_application_projections (
    projection_id, hub_user_did, org_did, org_domain, org_display_name,
    opening_number, opening_title, application_number, hub_status,
    pending_actions, applied_at, last_activity_at, opening_deleted
)
VALUES (
    sqlc.arg(projection_id), sqlc.arg(hub_user_did), sqlc.arg(org_did),
    sqlc.arg(org_domain), sqlc.arg(org_display_name),
    sqlc.arg(opening_number)::integer, sqlc.arg(opening_title),
    sqlc.arg(application_number)::integer, sqlc.arg(hub_status),
    sqlc.arg(pending_actions)::text[], sqlc.arg(applied_at),
    sqlc.arg(last_activity_at), sqlc.arg(opening_deleted)
)
ON CONFLICT (hub_user_did, org_did, opening_number, application_number)
DO UPDATE SET org_domain = EXCLUDED.org_domain,
    org_display_name = EXCLUDED.org_display_name,
    opening_title = EXCLUDED.opening_title, hub_status = EXCLUDED.hub_status,
    pending_actions = EXCLUDED.pending_actions,
    applied_at = EXCLUDED.applied_at,
    opening_deleted = EXCLUDED.opening_deleted,
    last_activity_at = EXCLUDED.last_activity_at, updated_at = now();

-- name: ListHubApplicationProjections :many
SELECT projection_id, org_domain::text AS org_domain, org_display_name,
    opening_number, opening_title, application_number, hub_status,
    pending_actions, applied_at, last_activity_at, opening_deleted
FROM vetchium.hub_application_projections
WHERE hub_user_did = sqlc.arg(hub_user_did)
  AND closed = sqlc.arg(closed)::boolean
  AND (sqlc.narg(query)::text IS NULL
      OR strpos(lower(org_display_name), lower(sqlc.narg(query)::text)) > 0
      OR strpos(lower(opening_title), lower(sqlc.narg(query)::text)) > 0)
  AND (NOT sqlc.arg(awaiting_answer)::boolean
      OR cardinality(pending_actions) > 0)
  AND (sqlc.narg(after_activity_at)::timestamptz IS NULL
      OR (last_activity_at, projection_id) <
         (sqlc.narg(after_activity_at)::timestamptz,
          sqlc.narg(after_projection_id)::uuid))
ORDER BY last_activity_at DESC, projection_id DESC
LIMIT sqlc.arg(page_limit);

-- name: CountHubApplicationProjections :one
SELECT count(*) FILTER (WHERE NOT closed)::integer AS active,
    count(*) FILTER (WHERE closed)::integer AS closed,
    count(*) FILTER (WHERE cardinality(pending_actions) > 0)::integer
        AS awaiting_answer
FROM vetchium.hub_application_projections
WHERE hub_user_did = sqlc.arg(hub_user_did);

-- An applicant cannot apply to an Opening again, so at most one row matches.
-- name: FindHubApplicationProjectionForOpening :one
SELECT org_domain::text AS org_domain, org_display_name, opening_number,
    opening_title, application_number, hub_status, pending_actions,
    applied_at, last_activity_at, opening_deleted
FROM vetchium.hub_application_projections
WHERE hub_user_did = sqlc.arg(hub_user_did)
  AND org_domain = sqlc.arg(org_domain)::text
  AND opening_number = sqlc.arg(opening_number)::integer;

-- The status before the event being applied, to tell a real change from a
-- repeat. No row means the first projection of the application.
-- name: GetHubApplicationProjectionStatus :one
SELECT hub_status
FROM vetchium.hub_application_projections
WHERE hub_user_did = sqlc.arg(hub_user_did)
  AND org_did = sqlc.arg(org_did)
  AND opening_number = sqlc.arg(opening_number)::integer
  AND application_number = sqlc.arg(application_number)::integer;

-- Runs beside the projection upsert of the same event, in the receiver's
-- audited transaction.
-- name: InsertHubApplicationNotice :exec
INSERT INTO vetchium.hub_application_notices (
    hub_user_did, notice, org_display_name, opening_title, opening_deleted
)
VALUES (
    sqlc.arg(hub_user_did), sqlc.arg(notice), sqlc.arg(org_display_name),
    sqlc.arg(opening_title), sqlc.arg(opening_deleted)
);

-- name: DeleteHubApplicationProjection :execrows
DELETE FROM vetchium.hub_application_projections
WHERE hub_user_did = sqlc.arg(hub_user_did)
  AND org_did = sqlc.arg(org_did)
  AND opening_number = sqlc.arg(opening_number)::integer
  AND application_number = sqlc.arg(application_number)::integer;
