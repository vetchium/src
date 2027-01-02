-- Moderation (agent-guides/moderation.md). A report runs in one transaction of
-- the target owner's number: EnsureModerationCase, LockModerationCase,
-- AddModerationReport.

-- Counts the reporter's reports since `since` and inserts only below cap_limit,
-- with no lock, as InsertPendingHubReplyText does: parallel reports can
-- overshoot the cap by the number in flight (MOD-REP-005). Zero rows means the
-- cap is reached. It runs beside an audited statement.
-- name: InsertHubSentReport :execrows
INSERT INTO vetchium.hub_sent_reports (sent_report_id, hub_user_did)
SELECT sqlc.arg(sent_report_id), sqlc.arg(hub_user_did)
WHERE (
    SELECT count(*)
    FROM vetchium.hub_sent_reports AS s
    WHERE s.hub_user_did = sqlc.arg(hub_user_did)
      AND s.created_at > sqlc.arg(since)::timestamptz
) < sqlc.arg(cap_limit)::bigint;

-- A report that no tenant took does not count (MOD-REP-005). It runs beside
-- the audit event of the command operation's outcome.
-- name: DeleteHubSentReport :execrows
DELETE FROM vetchium.hub_sent_reports
WHERE sent_report_id = sqlc.arg(sent_report_id);

-- The reads of what a Hub user can report (MOD-REP-001). Each finds the
-- target by the DID of its owner only while others can read it, and gives the
-- number that its case takes.

-- A live post or quote post, or a published Article when article is set.
-- name: FindReportablePost :one
SELECT p.country_shard_id
FROM vetchium.hub_posts AS p
JOIN vetchium.hub_users AS u ON u.hub_user_did = p.author_hub_user_did
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(owner_did)
  AND p.kind <> 'repeat'
  AND (p.kind = 'article') = sqlc.arg(article)::boolean
  AND p.state = 'live'
  AND u.hub_user_state = 'active';

-- A live reply at its author's tenant, which owns its words. The reporter's
-- tenant already read it live in the post owner's structure.
-- name: FindReportableReply :one
SELECT r.country_shard_id
FROM vetchium.hub_reply_texts AS r
JOIN vetchium.hub_users AS u ON u.hub_user_did = r.author_hub_user_did
WHERE r.reply_id = sqlc.arg(reply_id)
  AND r.post_id = sqlc.arg(post_id)
  AND r.author_hub_user_did = sqlc.arg(owner_did)
  AND r.state = 'live'
  AND u.hub_user_state = 'active';

-- An Opening that the Hub shows, by a domain of its active Org.
-- name: FindReportableOpening :one
SELECT o.country_shard_id
FROM vetchium.org_openings AS o
JOIN vetchium.orgs AS org ON org.org_did = o.org_did
JOIN vetchium.org_domains AS d ON d.org_did = o.org_did
WHERE o.org_did = sqlc.arg(owner_did)
  AND o.opening_number = sqlc.arg(opening_number)::integer
  AND o.opening_state IN ('published', 'paused', 'closed', 'expired')
  AND o.moderation_hidden_at IS NULL
  AND org.org_state = 'active'
  AND d.domain = sqlc.arg(domain)
  AND d.domain_state IN ('verified', 'failing', 'releasing');

-- name: FindReportableOrg :one
SELECT org.country_shard_id
FROM vetchium.orgs AS org
JOIN vetchium.org_domains AS d ON d.org_did = org.org_did
WHERE org.org_did = sqlc.arg(owner_did)
  AND org.org_state = 'active'
  AND d.domain = sqlc.arg(domain)
  AND d.domain_state IN ('verified', 'failing', 'releasing');

-- name: FindReportableHubUser :one
SELECT u.country_shard_id
FROM vetchium.hub_users AS u
WHERE u.hub_user_did = sqlc.arg(owner_did)
  AND u.hub_user_state = 'active';

-- The target's case, once (MOD-GEN-002). DO NOTHING rather than a no-op
-- update: a repeated report then changes no row and needs no audit event.
-- name: EnsureModerationCase :exec
INSERT INTO vetchium.moderation_cases (
    case_id, target_type, target_key, owner_did
)
VALUES (
    sqlc.arg(case_id), sqlc.arg(target_type), sqlc.arg(target_key),
    sqlc.arg(owner_did)
)
ON CONFLICT (target_type, target_key) DO NOTHING;

-- A statement of its own, so it sees a case that a concurrent first report
-- committed while EnsureModerationCase waited. No key column changes.
-- name: LockModerationCase :one
SELECT case_id, status, version
FROM vetchium.moderation_cases
WHERE target_type = sqlc.arg(target_type)
  AND target_key = sqlc.arg(target_key)
  AND country_shard_id = sqlc.arg(country_shard_id)
FOR NO KEY UPDATE;

-- Adds nothing while the reporter's earlier report is open (MOD-REP-008).
-- A new report opens a closed case and moves its version, so no decision ends
-- a report that its administrator never read (MOD-GEN-005). The audit event
-- holds no note (MOD-GEN-004).
-- name: AddModerationReport :one
WITH report AS (
    INSERT INTO vetchium.moderation_reports (
        report_id, case_id, reporter_hub_user_did, reporter_handle,
        reporter_country_shard_id, reason_code, note
    )
    VALUES (
        sqlc.arg(report_id), sqlc.arg(case_id),
        sqlc.arg(reporter_hub_user_did), sqlc.arg(reporter_handle),
        sqlc.arg(reporter_country_shard_id), sqlc.arg(reason_code),
        sqlc.narg(note)
    )
    ON CONFLICT (case_id, reporter_hub_user_did) WHERE state = 'open'
    DO NOTHING
    RETURNING case_id, reason_code
), counted AS (
    UPDATE vetchium.moderation_cases AS c
    SET open_reports = c.open_reports + 1,
        total_reports = c.total_reports + 1,
        state = 'open', version = c.version + 1, last_activity_at = now()
    FROM report
    WHERE c.case_id = report.case_id
    RETURNING c.case_id, c.target_type, report.reason_code
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        source, idempotency_key, payload
    )
    SELECT sqlc.arg(tenant_id), 'moderation.report.added', 'moderation_case',
        counted.case_id::text, sqlc.arg(actor_type)::text,
        sqlc.arg(actor_id)::text, sqlc.arg(source)::text,
        sqlc.narg(idempotency_key)::text,
        jsonb_build_object(
            'target_type', counted.target_type,
            'reason_code', counted.reason_code)
    FROM counted
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM report) AS inserted_rows,
    (SELECT count(*) FROM audit) AS audit_rows;

-- Newest activity first (MOD-CAS-001). reason_codes are the distinct codes of
-- the case's reports and decisions.
-- name: ListModerationCases :many
SELECT c.case_id, c.target_type, c.target_key, c.owner_did, c.status, c.state,
    c.version, c.open_reports, c.total_reports, c.created_at,
    c.last_activity_at, c.country_shard_id,
    ARRAY(
        SELECT r.reason_code FROM vetchium.moderation_reports AS r
        WHERE r.case_id = c.case_id
        UNION
        SELECT d.reason_code FROM vetchium.moderation_decisions AS d
        WHERE d.case_id = c.case_id AND d.reason_code IS NOT NULL
        ORDER BY 1
    )::text[] AS reason_codes
FROM vetchium.moderation_cases AS c
WHERE (sqlc.narg(state)::text IS NULL OR c.state = sqlc.narg(state)::text)
  AND (sqlc.narg(target_type)::text IS NULL
    OR c.target_type = sqlc.narg(target_type)::text)
  AND (sqlc.narg(status)::text IS NULL
    OR c.status = sqlc.narg(status)::text)
  AND (sqlc.narg(reason_code)::text IS NULL
    OR EXISTS (
        SELECT 1 FROM vetchium.moderation_reports AS r
        WHERE r.case_id = c.case_id
          AND r.reason_code = sqlc.narg(reason_code)::text)
    OR EXISTS (
        SELECT 1 FROM vetchium.moderation_decisions AS d
        WHERE d.case_id = c.case_id
          AND d.reason_code = sqlc.narg(reason_code)::text))
  AND (sqlc.narg(after_last_activity_at)::timestamptz IS NULL
    OR (c.last_activity_at, c.case_id) < (
        sqlc.narg(after_last_activity_at)::timestamptz,
        sqlc.narg(after_case_id)::uuid))
ORDER BY c.last_activity_at DESC, c.case_id DESC
LIMIT sqlc.arg(page_limit);

-- name: CountOpenModerationCases :many
SELECT target_type, count(*) AS cases
FROM vetchium.moderation_cases
WHERE state = 'open'
GROUP BY target_type;

-- name: GetModerationCase :one
SELECT c.case_id, c.target_type, c.target_key, c.owner_did, c.status, c.state,
    c.version, c.open_reports, c.total_reports, c.current_decision_id,
    c.created_at, c.last_activity_at, c.country_shard_id,
    ARRAY(
        SELECT r.reason_code FROM vetchium.moderation_reports AS r
        WHERE r.case_id = c.case_id
        UNION
        SELECT d.reason_code FROM vetchium.moderation_decisions AS d
        WHERE d.case_id = c.case_id AND d.reason_code IS NOT NULL
        ORDER BY 1
    )::text[] AS reason_codes
FROM vetchium.moderation_cases AS c
WHERE c.case_id = sqlc.arg(case_id);

-- One page of a case's reports, newest first (MOD-CAS-004).
-- name: ListModerationReports :many
SELECT report_id, reason_code, note, reporter_handle, state, created_at
FROM vetchium.moderation_reports
WHERE case_id = sqlc.arg(case_id)
  AND (sqlc.narg(after_created_at)::timestamptz IS NULL
    OR (created_at, report_id) < (
        sqlc.narg(after_created_at)::timestamptz,
        sqlc.narg(after_report_id)::uuid))
ORDER BY created_at DESC, report_id DESC
LIMIT sqlc.arg(page_limit);

-- Every decision of a case, newest first (MOD-CAS-004).
-- name: ListModerationDecisions :many
SELECT decision_id, action, reason_code, author_text, internal_note, notify,
    decided_by_email, decided_at
FROM vetchium.moderation_decisions
WHERE case_id = sqlc.arg(case_id)
ORDER BY decided_at DESC, decision_id DESC;
