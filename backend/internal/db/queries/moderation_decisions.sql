-- Decisions of administrators and their effects (agent-guides/moderation.md,
-- Decisions and Posts, replies, and Articles). A decision locks its case, then
-- the content, and commits once.

-- name: LockModerationCaseByID :one
SELECT case_id, target_type, target_key, owner_did, status, version,
    open_reports, country_shard_id
FROM vetchium.moderation_cases
WHERE case_id = sqlc.arg(case_id)
FOR NO KEY UPDATE;

-- The decision, the end of every open report (MOD-CAS-002), the case's new
-- status and version, the notice when notify is set, and the audit event, which
-- holds no words (MOD-GEN-004). Run only while the caller holds the case.
-- name: RecordModerationDecision :one
WITH ended AS (
    UPDATE vetchium.moderation_reports AS r
    SET state = sqlc.arg(report_state)
    WHERE r.case_id = sqlc.arg(case_id)
      AND r.state = 'open'
    RETURNING r.report_id
), decision AS (
    INSERT INTO vetchium.moderation_decisions (
        decision_id, case_id, action, reason_code, author_text, internal_note,
        notify, decided_by_admin_user_id, decided_by_email
    )
    SELECT sqlc.arg(decision_id), sqlc.arg(case_id), sqlc.arg(action),
        sqlc.narg(reason_code), sqlc.narg(author_text),
        sqlc.narg(internal_note), sqlc.arg(notify), a.admin_user_id,
        a.email_address
    FROM vetchium.admin_users AS a
    WHERE a.admin_user_id = sqlc.arg(actor_admin_user_id)
    RETURNING decision_id, case_id
), updated AS (
    UPDATE vetchium.moderation_cases AS c
    SET status = sqlc.arg(status),
        current_decision_id = CASE
            WHEN sqlc.arg(status)::text = 'visible' THEN NULL
            WHEN sqlc.arg(action)::text = 'dismiss_reports'
                THEN c.current_decision_id
            ELSE decision.decision_id
        END,
        state = 'closed', open_reports = 0, version = c.version + 1,
        last_activity_at = now()
    FROM decision
    WHERE c.case_id = decision.case_id
    RETURNING c.case_id, c.target_type
), notice AS (
    INSERT INTO vetchium.moderation_notices (decision_id)
    SELECT decision.decision_id
    FROM decision
    WHERE sqlc.arg(notify)::boolean
    RETURNING notice_id
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        source, payload
    )
    SELECT sqlc.arg(tenant_id), 'admin.moderation-case.decided',
        'moderation_case', updated.case_id::text, 'admin',
        sqlc.arg(actor_admin_user_id)::uuid::text, 'admin-api',
        jsonb_strip_nulls(jsonb_build_object(
            'target_type', updated.target_type,
            'action', sqlc.arg(action)::text,
            'reason_code', sqlc.narg(reason_code)::text))
    FROM updated
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM updated)::bigint AS updated_rows,
    (SELECT count(*) FROM audit)::bigint AS audit_rows,
    (SELECT count(*) FROM ended)::bigint AS ended_reports,
    (SELECT count(*) FROM notice)::bigint AS notices;

-- name: LockModerationPost :one
SELECT p.post_id, p.kind, p.state, p.version, p.quote_target_type,
    p.quote_owner_did, p.quote_target_id
FROM vetchium.hub_posts AS p
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(owner_did)
FOR NO KEY UPDATE;

-- Hides or restores a locked post. Its replies, quotes, Repeats, and counts
-- stay, and no fan-out row or Timeline entry is made (MOD-PST-001, MOD-PST-002).
-- name: SetModerationPostState :execrows
UPDATE vetchium.hub_posts
SET state = sqlc.arg(state)
WHERE post_id = sqlc.arg(post_id);

-- Takes a locked post down, so post cleanup runs (MOD-PST-003).
-- name: TakeDownModerationPost :one
WITH updated AS (
    UPDATE vetchium.hub_posts AS p
    SET state = 'taken_down', body = NULL, removed_at = now(),
        version = p.version + 1
    WHERE p.post_id = sqlc.arg(post_id)
    RETURNING p.post_id, p.version
), cleared AS (
    DELETE FROM vetchium.hub_post_revisions AS r
    USING updated
    WHERE r.post_id = updated.post_id
)
SELECT updated.version FROM updated;

-- The Article behind a taken down Article post (MOD-PST-003). The caller ends
-- its image references first.
-- name: DeleteModerationArticle :execrows
DELETE FROM vetchium.hub_articles
WHERE article_id = sqlc.arg(article_id)
  AND author_hub_user_did = sqlc.arg(owner_did);

-- name: LockModerationReply :one
SELECT r.reply_id, r.post_id, r.post_owner_hub_user_did, r.state, r.version
FROM vetchium.hub_reply_texts AS r
WHERE r.reply_id = sqlc.arg(reply_id)
  AND r.author_hub_user_did = sqlc.arg(owner_did)
FOR NO KEY UPDATE;

-- Hides or restores a locked reply (MOD-PST-004).
-- name: SetModerationReplyState :one
UPDATE vetchium.hub_reply_texts AS r
SET state = sqlc.arg(state), version = r.version + 1
WHERE r.reply_id = sqlc.arg(reply_id)
RETURNING r.version;

-- name: TakeDownModerationReply :one
WITH updated AS (
    UPDATE vetchium.hub_reply_texts AS r
    SET state = 'taken_down', body = NULL, removed_at = now(),
        version = r.version + 1
    WHERE r.reply_id = sqlc.arg(reply_id)
    RETURNING r.reply_id, r.version
), cleared AS (
    DELETE FROM vetchium.hub_reply_revisions AS v
    USING updated
    WHERE v.reply_id = updated.reply_id
)
SELECT updated.version FROM updated;

-- The label of each hidden item of one author (MOD-PST-006). Read it only for
-- the author.
-- name: GetModerationLabels :many
SELECT c.target_type, c.target_key, d.reason_code, d.author_text, d.decided_at
FROM vetchium.moderation_cases AS c
JOIN vetchium.moderation_decisions AS d
    ON d.decision_id = c.current_decision_id
WHERE c.target_type = ANY(sqlc.arg(target_types)::text[])
  AND c.target_key = ANY(sqlc.arg(target_keys)::text[])
  AND c.owner_did = sqlc.arg(owner_did)
  AND c.status = 'hidden';

-- The lock of sign-in, the second factor, and a password reset
-- (LockHubUserCredentialMutation).
-- name: LockModerationHubUser :one
SELECT handle, hub_user_state, country_shard_id
FROM vetchium.hub_users
WHERE hub_user_did = sqlc.arg(hub_user_did)
FOR NO KEY UPDATE;

-- Ends the account's access (MOD-USR-001). A statement of its own after the
-- lock, so it sees a session that a sign-in committed while the lock waited.
-- version orders the events of the user's decisions: a case's version restarts
-- when retention deletes the case. It runs beside the decision's audit event.
-- name: SuspendModerationHubUser :one
WITH updated AS (
    UPDATE vetchium.hub_users AS u
    SET hub_user_state = 'disabled', updated_at = now()
    WHERE u.hub_user_did = sqlc.arg(hub_user_did)
    RETURNING u.hub_user_did
), sessions AS (
    DELETE FROM vetchium.hub_sessions AS s
    USING updated
    WHERE s.hub_user_did = updated.hub_user_did
), challenges AS (
    DELETE FROM vetchium.hub_login_challenges AS c
    USING updated
    WHERE c.hub_user_did = updated.hub_user_did
), resets AS (
    DELETE FROM vetchium.hub_password_reset_tokens AS t
    USING updated
    WHERE t.hub_user_did = updated.hub_user_did
)
SELECT (extract(epoch FROM clock_timestamp()) * 1000000)::bigint AS version
FROM updated;

-- It restores no session (MOD-USR-007).
-- name: ReinstateModerationHubUser :one
UPDATE vetchium.hub_users
SET hub_user_state = 'active', updated_at = now()
WHERE hub_user_did = sqlc.arg(hub_user_did)
RETURNING (extract(epoch FROM clock_timestamp()) * 1000000)::bigint AS version;

-- Why a suspended Hub user cannot sign in (MOD-USR-002). Read it only after
-- the correct password.
-- name: GetHubUserSuspension :one
SELECT d.reason_code, d.author_text
FROM vetchium.moderation_cases AS c
JOIN vetchium.moderation_decisions AS d
    ON d.decision_id = c.current_decision_id
WHERE c.target_type = 'hub_user'
  AND c.target_key = sqlc.arg(target_key)
  AND c.status = 'suspended';

-- The domain row locks before the Org row, as a domain's release and re-claim
-- take them, so neither changes the domain while a decision reads it.
-- name: LockModerationOrgDomain :one
SELECT domain
FROM vetchium.org_domains
WHERE org_did = sqlc.arg(org_did)
FOR NO KEY UPDATE;

-- name: LockModerationOrg :one
SELECT org_state
FROM vetchium.orgs
WHERE org_did = sqlc.arg(org_did)
FOR NO KEY UPDATE;

-- The lock that sign-in, the second factor, and a password reset take on one
-- user, so whatever they committed is there for the next statement to delete,
-- and whatever starts later reads the Org's new state.
-- name: LockModerationOrgUsers :many
SELECT org_user_id
FROM vetchium.org_users
WHERE org_did = sqlc.arg(org_did)
ORDER BY org_user_id
FOR UPDATE;

-- Ends every user's access (MOD-ORG-001). suspended_at stays: it records a
-- domain suspension, which a reinstatement may return to.
-- name: SuspendModerationOrg :execrows
WITH updated AS (
    UPDATE vetchium.orgs AS o
    SET org_state = 'admin_suspended', updated_at = now()
    WHERE o.org_did = sqlc.arg(org_did)
    RETURNING o.org_did
), users AS (
    SELECT u.org_user_id
    FROM vetchium.org_users AS u
    JOIN updated ON updated.org_did = u.org_did
), sessions AS (
    DELETE FROM vetchium.org_sessions AS s
    USING users
    WHERE s.org_user_id = users.org_user_id
), challenges AS (
    DELETE FROM vetchium.org_login_challenges AS c
    USING users
    WHERE c.org_user_id = users.org_user_id
), resets AS (
    DELETE FROM vetchium.org_password_reset_tokens AS t
    USING users
    WHERE t.org_user_id = users.org_user_id
)
SELECT org_did FROM updated;

-- An Org whose domain is verified or failing returns to active, any other to
-- the suspension of a lost domain (MOD-ORG-004). It restores no session.
-- name: ReinstateModerationOrg :execrows
UPDATE vetchium.orgs AS o
SET org_state = CASE
        WHEN d.domain_state IN ('verified', 'failing')
        THEN 'active'::vetchium.org_state
        ELSE 'suspended'::vetchium.org_state
    END,
    suspended_at = CASE
        WHEN d.domain_state IN ('verified', 'failing') THEN NULL
        ELSE COALESCE(o.suspended_at, now())
    END,
    updated_at = now()
FROM vetchium.org_domains AS d
WHERE o.org_did = sqlc.arg(org_did)
  AND d.org_did = o.org_did;

-- Why an Org suspended by Vetchium cannot sign in (MOD-ORG-002). Read it only
-- after the correct password.
-- name: GetOrgSuspension :one
SELECT d.reason_code, d.author_text
FROM vetchium.moderation_cases AS c
JOIN vetchium.moderation_decisions AS d
    ON d.decision_id = c.current_decision_id
WHERE c.target_type = 'org'
  AND c.target_key = sqlc.arg(target_key)
  AND c.status = 'suspended';

-- One page of the open Applications of suspended Hub users in one
-- `country_shard`, for the job that withdraws them (MOD-USR-005).
-- name: ListSuspendedHubApplications :many
SELECT a.projection_id, a.hub_user_did, a.org_did, a.opening_number,
    a.application_number, c.current_decision_id AS decision_id
FROM vetchium.hub_application_projections AS a
JOIN vetchium.hub_users AS u
    ON u.hub_user_did = a.hub_user_did
    AND u.country_shard_id = a.country_shard_id
JOIN vetchium.moderation_cases AS c
    ON c.target_type = 'hub_user'
    AND c.owner_did = u.hub_user_did
    AND c.status = 'suspended'
WHERE a.country_shard_id = sqlc.arg(country_shard_id)
  AND u.hub_user_state = 'disabled'
  AND NOT a.closed
  AND a.projection_id > sqlc.arg(after_projection_id)
ORDER BY a.projection_id
LIMIT sqlc.arg(page_limit);

-- Held while a withdrawal's operation is stored, so a reinstatement waits for
-- it and a user reinstated before it is not withdrawn.
-- name: LockHubUserForWithdrawal :one
SELECT hub_user_state
FROM vetchium.hub_users
WHERE hub_user_did = sqlc.arg(hub_user_did)
FOR SHARE;

-- What a `country_shard` knows of a suspended Hub user (MOD-USR-004). A
-- reinstated account keeps its row. The receipt's audit event covers it.
-- name: SetHubSuspendedAccount :exec
INSERT INTO vetchium.hub_suspended_accounts (
    hub_user_did, handle, account_country_shard_id, suspended, version
)
VALUES (
    sqlc.arg(hub_user_did), sqlc.arg(handle),
    sqlc.arg(account_country_shard_id), sqlc.arg(suspended),
    sqlc.arg(version)
)
ON CONFLICT (hub_user_did, country_shard_id) DO UPDATE
SET handle = EXCLUDED.handle,
    account_country_shard_id = EXCLUDED.account_country_shard_id,
    suspended = EXCLUDED.suspended, version = EXCLUDED.version,
    updated_at = now()
WHERE hub_suspended_accounts.version < EXCLUDED.version;
