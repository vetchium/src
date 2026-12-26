-- Deletes at most one batch per table and run, like administrator
-- housekeeping, so a backlog cannot monopolize the database.

-- name: PruneOrgEphemeralData :one
WITH sessions AS (
    DELETE FROM vetchium.org_sessions AS s
    WHERE s.org_session_id IN (
        SELECT candidate.org_session_id
        FROM vetchium.org_sessions AS candidate
        WHERE candidate.expires_at <= now()
          AND candidate.country_shard_id = sqlc.arg(country_shard_id)
        ORDER BY candidate.expires_at
        LIMIT 1000
    )
    RETURNING s.org_session_id
), challenges AS (
    DELETE FROM vetchium.org_login_challenges AS c
    WHERE c.org_login_challenge_id IN (
        SELECT candidate.org_login_challenge_id
        FROM vetchium.org_login_challenges AS candidate
        WHERE (candidate.expires_at <= now()
               OR candidate.consumed_at IS NOT NULL
               OR NOT candidate.active)
          AND candidate.country_shard_id = sqlc.arg(country_shard_id)
        ORDER BY candidate.created_at
        LIMIT 1000
    )
    RETURNING c.org_login_challenge_id
), enrollments AS (
    DELETE FROM vetchium.org_totp_enrollments AS e
    WHERE e.org_totp_enrollment_id IN (
        SELECT candidate.org_totp_enrollment_id
        FROM vetchium.org_totp_enrollments AS candidate
        WHERE (candidate.expires_at <= now()
               OR candidate.consumed_at IS NOT NULL
               OR NOT candidate.active)
          AND candidate.country_shard_id = sqlc.arg(country_shard_id)
        ORDER BY candidate.created_at
        LIMIT 1000
    )
    RETURNING e.org_totp_enrollment_id
), resets AS (
    DELETE FROM vetchium.org_password_reset_tokens AS r
    WHERE r.org_password_reset_token_id IN (
        SELECT candidate.org_password_reset_token_id
        FROM vetchium.org_password_reset_tokens AS candidate
        WHERE (candidate.expires_at <= now()
               OR candidate.consumed_at IS NOT NULL
               OR NOT candidate.active)
          AND candidate.country_shard_id = sqlc.arg(country_shard_id)
        ORDER BY candidate.created_at
        LIMIT 1000
    )
    RETURNING r.org_password_reset_token_id
), signups AS (
    DELETE FROM vetchium.org_signup_requests AS s
    WHERE s.org_signup_request_id IN (
        SELECT candidate.org_signup_request_id
        FROM vetchium.org_signup_requests AS candidate
        WHERE (candidate.expires_at <= now()
               OR NOT candidate.active)
          AND candidate.country_shard_id = sqlc.arg(country_shard_id)
        ORDER BY candidate.created_at
        LIMIT 1000
    )
    RETURNING s.org_signup_request_id
), invitations AS (
    -- An expired invitation stays listed so it can be resent; it is pruned
    -- only after a month, never in the window a manager may still act on it.
    DELETE FROM vetchium.org_user_invitations AS i
    WHERE i.org_invitation_id IN (
        SELECT candidate.org_invitation_id
        FROM vetchium.org_user_invitations AS candidate
        WHERE (candidate.expires_at <= now() - interval '30 days'
               OR NOT candidate.active)
          AND candidate.country_shard_id = sqlc.arg(country_shard_id)
        ORDER BY candidate.created_at
        LIMIT 1000
    )
    RETURNING i.org_invitation_id
),
-- Outbox ciphertext can contain a signup or reset link, so it is kept only
-- for a day after delivery ends, whether it succeeded or not.
outbox AS (
    DELETE FROM vetchium.org_email_outbox AS o
    WHERE o.org_email_outbox_id IN (
        SELECT candidate.org_email_outbox_id
        FROM vetchium.org_email_outbox AS candidate
        WHERE (candidate.sent_at IS NOT NULL OR candidate.failed_at IS NOT NULL)
          AND candidate.created_at <= now() - interval '1 day'
          AND candidate.country_shard_id = sqlc.arg(country_shard_id)
        ORDER BY candidate.created_at
        LIMIT 1000
    )
    RETURNING o.org_email_outbox_id
), summary AS (
    SELECT
        (SELECT count(*) FROM sessions)::bigint AS sessions,
        (SELECT count(*) FROM challenges)::bigint AS challenges,
        (SELECT count(*) FROM enrollments)::bigint AS enrollments,
        (SELECT count(*) FROM resets)::bigint AS resets,
        (SELECT count(*) FROM signups)::bigint AS signups,
        (SELECT count(*) FROM invitations)::bigint AS invitations,
        (SELECT count(*) FROM outbox)::bigint AS outbox
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        source, payload
    )
    SELECT
        sqlc.arg(tenant_id),
        'org.housekeeping.pruned',
        'housekeeping_batch',
        gen_random_uuid()::text,
        'worker',
        'workers',
        'workers',
        to_jsonb(summary)
    FROM summary
    WHERE sessions + challenges + enrollments + resets + signups + invitations + outbox > 0
)
SELECT
    (sessions + challenges + enrollments + resets + signups + invitations + outbox)::bigint
        AS deleted_count
FROM summary;

-- name: ListPrunableOrgEphemeralShards :many
SELECT country_shard_id FROM vetchium.org_sessions
WHERE expires_at <= now()
UNION
SELECT country_shard_id FROM vetchium.org_login_challenges
WHERE expires_at <= now() OR consumed_at IS NOT NULL OR NOT active
UNION
SELECT country_shard_id FROM vetchium.org_totp_enrollments
WHERE expires_at <= now() OR consumed_at IS NOT NULL OR NOT active
UNION
SELECT country_shard_id FROM vetchium.org_password_reset_tokens
WHERE expires_at <= now() OR consumed_at IS NOT NULL OR NOT active
UNION
SELECT country_shard_id FROM vetchium.org_signup_requests
WHERE expires_at <= now() OR NOT active
UNION
SELECT country_shard_id FROM vetchium.org_user_invitations
WHERE expires_at <= now() - interval '30 days' OR NOT active
UNION
SELECT country_shard_id FROM vetchium.org_email_outbox
WHERE (sent_at IS NOT NULL OR failed_at IS NOT NULL)
  AND created_at <= now() - interval '1 day';
