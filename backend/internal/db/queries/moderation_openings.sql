-- Hide, restore, and delete of an Opening (agent-guides/moderation.md,
-- Openings). A decision locks its case, then the Opening, then every
-- application of the Opening, in the order every hiring write that locks both
-- takes them.

-- name: LockModerationOpening :one
SELECT o.org_opening_id, o.opening_state, o.moderation_hidden_at,
    o.moderation_deleted_at
FROM vetchium.org_openings AS o
WHERE o.org_did = sqlc.arg(org_did)
  AND o.opening_number = sqlc.arg(opening_number)::integer
FOR NO KEY UPDATE;

-- A write on an application that holds its lock finishes first, and a later
-- one reads the Opening's new state (MOD-OPN-003).
-- name: LockModerationOpeningApplications :many
SELECT a.org_application_id, a.application_state,
    (a.removed_at IS NOT NULL)::boolean AS removed
FROM vetchium.org_applications AS a
WHERE a.org_opening_id = sqlc.arg(org_opening_id)
ORDER BY a.org_application_id
FOR NO KEY UPDATE;

-- name: HideModerationOpening :execrows
UPDATE vetchium.org_openings
SET moderation_hidden_at = now(), updated_at = now()
WHERE org_opening_id = sqlc.arg(org_opening_id)
  AND moderation_hidden_at IS NULL;

-- Moves the deadline of every open offer later by the time the Opening was
-- hidden (MOD-OPN-005), and moves the version of its application, which the
-- Hub projection orders by. The warning of a nearing deadline can be sent
-- again for the new one. Run before the Opening is restored.
-- name: ShiftModerationOpeningOffers :many
WITH shifted AS (
    UPDATE vetchium.org_application_offers AS f
    SET respond_by = f.respond_by + (now() - o.moderation_hidden_at),
        expiring_notified_at = NULL
    FROM vetchium.org_applications AS a, vetchium.org_openings AS o
    WHERE o.org_opening_id = sqlc.arg(org_opening_id)
      AND o.moderation_hidden_at IS NOT NULL
      AND a.org_opening_id = o.org_opening_id
      AND a.application_state = 'offered'
      AND f.org_application_id = a.org_application_id
      AND f.offer_status = 'extended'
    RETURNING f.org_application_id
)
UPDATE vetchium.org_applications AS a
SET version = a.version + 1, updated_at = now()
FROM shifted
WHERE a.org_application_id = shifted.org_application_id
RETURNING a.org_application_id;

-- name: RestoreModerationOpening :execrows
UPDATE vetchium.org_openings
SET moderation_hidden_at = NULL, updated_at = now()
WHERE org_opening_id = sqlc.arg(org_opening_id)
  AND moderation_hidden_at IS NOT NULL
  AND moderation_deleted_at IS NULL;

-- Deletes a locked hidden Opening (MOD-OPN-007): a published or paused one
-- closes, the working copy goes, the live words are cleared, and a pending
-- request is cancelled with its history and audit. The history names no
-- administrator. The number stays used.
-- Activity statements keep their facts without the title.
-- name: DeleteModerationOpeningContent :one
WITH deleted AS (
    UPDATE vetchium.org_openings AS o
    SET moderation_deleted_at = now(), updated_at = now(),
        version = o.version + 1,
        opening_state = CASE
            WHEN o.opening_state IN ('published', 'paused')
                THEN 'closed'::vetchium.org_opening_state
            ELSE o.opening_state END,
        ended_at = COALESCE(o.ended_at, now())
    WHERE o.org_opening_id = sqlc.arg(org_opening_id)
      AND o.moderation_hidden_at IS NOT NULL
      AND o.moderation_deleted_at IS NULL
    RETURNING o.org_opening_id, o.org_did, o.opening_number, o.version
), working AS (
    DELETE FROM vetchium.org_opening_contents AS c
    USING deleted
    WHERE c.org_opening_id = deleted.org_opening_id AND c.slot = 'working'
), live AS (
    UPDATE vetchium.org_opening_contents AS c
    SET title = 'Removed Opening', description = NULL,
        location_details = NULL, questions = NULL, moderation_removed = true,
        updated_at = now()
    FROM deleted
    WHERE c.org_opening_id = deleted.org_opening_id AND c.slot = 'live'
), cancelled AS (
    UPDATE vetchium.org_opening_requests AS r
    SET request_state = 'cancelled', decided_at = now()
    FROM deleted
    WHERE r.org_opening_id = deleted.org_opening_id
      AND r.request_state = 'pending'
    RETURNING r.org_opening_id, r.org_opening_request_id, r.request_kind
), deleted_history AS (
    INSERT INTO vetchium.org_opening_history (
        org_opening_history_id, org_opening_id, action, actor_kind,
        opening_version
    )
    SELECT gen_random_uuid(), deleted.org_opening_id, 'deleted', 'admin',
        deleted.version
    FROM deleted
), cancelled_history AS (
    INSERT INTO vetchium.org_opening_history (
        org_opening_history_id, org_opening_id, action, actor_kind,
        org_opening_request_id, request_kind, request_state, opening_version
    )
    SELECT gen_random_uuid(), cancelled.org_opening_id, 'cancelled', 'admin',
        cancelled.org_opening_request_id, cancelled.request_kind,
        'cancelled', deleted.version
    FROM cancelled JOIN deleted USING (org_opening_id)
), cancelled_audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        subject_org_did, source, payload
    )
    SELECT sqlc.arg(tenant_id), 'org.opening.cancelled', 'org_opening',
        deleted.org_did::text || ':' || deleted.opening_number::text,
        'admin', sqlc.arg(actor_admin_user_id)::uuid::text, deleted.org_did,
        'admin-api',
        jsonb_build_object('opening_number', deleted.opening_number,
            'action', 'cancelled', 'request_kind', cancelled.request_kind,
            'outcome', 'cancelled', 'version', deleted.version)
    FROM cancelled JOIN deleted USING (org_opening_id)
), facts AS (
    UPDATE vetchium.org_activity_facts AS f
    SET opening_title = 'Removed Opening'
    FROM vetchium.org_applications AS a, deleted
    WHERE a.org_opening_id = deleted.org_opening_id
      AND f.org_application_id = a.org_application_id
)
SELECT (SELECT count(*) FROM deleted)::bigint AS deleted_rows;

-- Every application of a deleted Opening that is not terminal ends, with the
-- effects of HP-STA-002.
-- name: EndModerationOpeningApplications :many
WITH changed AS (
    UPDATE vetchium.org_applications AS a
    SET application_state = 'not_progressing', version = a.version + 1,
        updated_at = now()
    WHERE a.org_opening_id = sqlc.arg(org_opening_id)
      AND a.application_state IN
          ('submitted', 'in_pipeline', 'offered', 'offer_accepted')
    RETURNING a.org_application_id
), ended AS (
    UPDATE vetchium.org_application_offers AS f
    SET offer_status = 'withdrawn', ended_at = now()
    FROM changed
    WHERE f.org_application_id = changed.org_application_id
      AND f.offer_status = 'extended'
    RETURNING f.org_application_id
), cancelled AS (
    SELECT vetchium.cancel_upcoming_interviews(
        ARRAY(SELECT org_application_id FROM changed)) AS interviews,
        vetchium.end_pending_consents(
        ARRAY(SELECT org_application_id FROM changed)) AS consents,
        vetchium.end_provider_access(
        ARRAY(SELECT org_application_id FROM changed)) AS access
)
SELECT changed.org_application_id
FROM changed
WHERE EXISTS (SELECT 1 FROM cancelled);

-- Moves the version of applications that a deletion did not change, so the Hub
-- takes their new title.
-- name: BumpModerationOpeningApplications :many
UPDATE vetchium.org_applications AS a
SET version = a.version + 1
WHERE a.org_application_id = ANY(sqlc.arg(application_ids)::uuid[])
RETURNING a.org_application_id;
