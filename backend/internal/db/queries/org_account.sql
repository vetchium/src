-- name: GetOrgMyInfo :one
SELECT
    u.email_address,
    u.preferred_language,
    o.display_name,
    o.country,
    o.default_language,
    o.org_state,
    o.org_plan_oid,
    (u.home_setup_dismissed_at IS NOT NULL)::boolean AS home_setup_dismissed,
    d.domain,
    d.domain_state,
    d.verification_token,
    d.last_verified_at,
    d.failing_since,
    EXISTS (
        SELECT 1 FROM vetchium.org_user_totp_credentials AS t
        WHERE t.org_user_id = u.org_user_id
    ) AS totp_enabled,
    (
        SELECT count(*)
        FROM vetchium.org_totp_recovery_codes AS r
        WHERE r.org_user_id = u.org_user_id AND r.consumed_at IS NULL
    )::bigint AS recovery_codes_remaining,
    ARRAY(
        SELECT ep.permission
        FROM vetchium.org_effective_permissions AS ep
        WHERE ep.org_user_id = u.org_user_id
        ORDER BY ep.permission
    )::text [] AS permissions,
    ARRAY(
        SELECT l.capability_oid
        FROM vetchium.org_listings AS l
        WHERE l.org_did = o.org_did
        UNION
        SELECT p.capability_oid
        FROM vetchium.org_engagement_projections AS p
        WHERE p.provider_org_did = o.org_did
        ORDER BY 1
    )::text [] AS marketplace_capabilities
FROM vetchium.org_users AS u
JOIN vetchium.orgs AS o ON o.org_did = u.org_did
JOIN vetchium.org_domains AS d ON d.org_did = o.org_did
WHERE u.org_user_id = sqlc.arg(org_user_id)
  AND u.org_user_state = 'active';

-- Dismissing again changes nothing and writes no audit event. The answer is
-- whether the user is active.
-- name: DismissOrgHomeSetup :one
WITH updated AS (
    UPDATE vetchium.org_users
    SET home_setup_dismissed_at = now(), updated_at = now()
    WHERE org_user_id = sqlc.arg(org_user_id)
      AND org_user_state = 'active'
      AND home_setup_dismissed_at IS NULL
    RETURNING org_user_id
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        source, payload
    )
    SELECT
        sqlc.arg(tenant_id), 'org.user.home_setup_dismissed', 'org_user',
        org_user_id::text, 'org_user', org_user_id::text, 'orgs-api',
        '{}'::jsonb
    FROM updated
)
SELECT EXISTS (
    SELECT 1 FROM vetchium.org_users AS u
    WHERE u.org_user_id = sqlc.arg(org_user_id)
      AND u.org_user_state = 'active'
) AS active;

-- name: OrgUserHoldsPermission :one
SELECT EXISTS (
    SELECT 1
    FROM vetchium.org_effective_permissions AS ep
    JOIN vetchium.org_users AS u ON u.org_user_id = ep.org_user_id
    WHERE ep.org_user_id = sqlc.arg(org_user_id)
      AND ep.permission = sqlc.arg(permission)
      AND u.org_user_state = 'active'
) AS held;
