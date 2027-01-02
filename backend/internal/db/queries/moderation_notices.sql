-- The emails that decisions with notify owe their authors (MOD-NTC) and the
-- retention of moderation records (MOD-RET-001).

-- name: ListModerationNoticeShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.moderation_notices;

-- The caller queues the emails in the same transaction, so a failure puts the
-- notice back. It reads nothing of the reports or the internal note.
-- name: ClaimModerationNotice :one
WITH candidate AS (
    SELECT notice_id
    FROM vetchium.moderation_notices
    WHERE moderation_notices.country_shard_id = sqlc.arg(country_shard_id)
    ORDER BY created_at, notice_id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
), claimed AS (
    DELETE FROM vetchium.moderation_notices AS n
    USING candidate
    WHERE n.notice_id = candidate.notice_id
    RETURNING n.decision_id
)
SELECT d.decision_id, d.action, d.reason_code, d.author_text, c.target_type,
    c.target_key, c.owner_did
FROM claimed
JOIN vetchium.moderation_decisions AS d ON d.decision_id = claimed.decision_id
JOIN vetchium.moderation_cases AS c ON c.case_id = d.case_id;

-- The three reads below name the item of a notice (MOD-NTC-002). They read no
-- title and no words. Content that is removed or taken down keeps only its date
-- of publication.

-- name: GetModerationNoticePost :one
SELECT u.handle, p.created_at,
    (p.state IN ('removed', 'taken_down'))::boolean AS gone,
    (p.state = 'unpublished')::boolean AS unpublished
FROM vetchium.hub_posts AS p
JOIN vetchium.hub_users AS u ON u.hub_user_did = p.author_hub_user_did
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(owner_did);

-- name: GetModerationNoticeReply :one
SELECT r.post_owner_handle, r.post_id, r.created_at,
    (r.state IN ('removed', 'taken_down'))::boolean AS gone
FROM vetchium.hub_reply_texts AS r
WHERE r.reply_id = sqlc.arg(reply_id)
  AND r.author_hub_user_did = sqlc.arg(owner_did);

-- name: GetModerationNoticeOpening :one
SELECT (o.moderation_deleted_at IS NOT NULL)::boolean AS gone
FROM vetchium.org_openings AS o
WHERE o.org_did = sqlc.arg(org_did)
  AND o.opening_number = sqlc.arg(opening_number);

-- The author's account in any state: a suspension is one of the decisions a
-- notice tells of (MOD-NTC-002).
-- name: GetModerationNoticeHubRecipient :one
SELECT email_address, preferred_language
FROM vetchium.hub_users
WHERE hub_user_did = sqlc.arg(hub_user_did);

-- Every active superadmin, whatever the Org's state (MOD-NTC-002), with the
-- domain that every Org email names.
-- name: ListModerationNoticeOrgRecipients :many
SELECT u.email_address, u.preferred_language, d.domain::text AS domain
FROM vetchium.org_users AS u
JOIN vetchium.org_domains AS d ON d.org_did = u.org_did
WHERE u.org_did = sqlc.arg(org_did)
  AND u.org_user_state = 'active'
  AND EXISTS (
      SELECT 1 FROM vetchium.org_effective_permissions AS p
      WHERE p.org_user_id = u.org_user_id
        AND p.permission = 'org:superadmin'
  )
ORDER BY u.org_user_id;

-- name: QueueModerationHubEmail :execrows
INSERT INTO vetchium.hub_email_outbox (
    kind, recipient_email_address, preferred_language, payload_ciphertext
)
VALUES (
    'moderation-decision', sqlc.arg(recipient_email_address),
    sqlc.arg(preferred_language), sqlc.arg(payload_ciphertext)
);

-- name: QueueModerationOrgEmail :execrows
INSERT INTO vetchium.org_email_outbox (
    kind, recipient_email_address, preferred_language, payload_ciphertext
)
VALUES (
    'moderation-decision', sqlc.arg(recipient_email_address),
    sqlc.arg(preferred_language), sqlc.arg(payload_ciphertext)
);

-- The one audit event of a notice, queued or dropped. It names no address and
-- no text.
-- name: AuditModerationNotice :exec
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, actor_id, source,
    payload
)
VALUES (
    sqlc.arg(tenant_id), sqlc.arg(action), 'moderation_decision',
    sqlc.arg(decision_id)::text, 'worker', 'moderation-notice', 'workers',
    jsonb_build_object('emails', sqlc.arg(emails)::integer)
);

-- A hidden case is not kept once its content is no longer stored as hidden:
-- its author or a retention job removed it. A hidden case of any other target
-- type does not exist.
-- name: ListPurgeableModerationCaseShards :many
SELECT DISTINCT c.country_shard_id
FROM vetchium.moderation_cases AS c
WHERE c.state = 'closed'
  AND c.status IN ('visible', 'deleted', 'hidden')
  AND c.last_activity_at
      < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
  AND (c.status <> 'hidden' OR NOT CASE
      WHEN c.target_type IN ('post', 'article') THEN EXISTS (
          SELECT 1 FROM vetchium.hub_posts AS p
          WHERE p.post_id = c.target_key AND p.state = 'hidden')
      WHEN c.target_type = 'reply' THEN EXISTS (
          SELECT 1 FROM vetchium.hub_reply_texts AS r
          WHERE r.reply_id = c.target_key AND r.state = 'hidden')
      WHEN c.target_type = 'opening' THEN EXISTS (
          SELECT 1 FROM vetchium.org_openings AS o
          WHERE o.org_did = c.owner_did
            AND o.opening_number = split_part(c.target_key, ':', 2)::integer
            AND o.moderation_hidden_at IS NOT NULL)
      ELSE true
  END);

-- Reports, decisions, and notices cascade from the case. SKIP LOCKED leaves a
-- case that a decision or a report holds for the next run.
-- name: PurgeModerationCases :execrows
WITH batch AS MATERIALIZED (
    SELECT c.case_id
    FROM vetchium.moderation_cases AS c
    WHERE c.country_shard_id = sqlc.arg(country_shard_id)
      AND c.state = 'closed'
      AND c.status IN ('visible', 'deleted', 'hidden')
      AND c.last_activity_at
          < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
      AND (c.status <> 'hidden' OR NOT CASE
          WHEN c.target_type IN ('post', 'article') THEN EXISTS (
              SELECT 1 FROM vetchium.hub_posts AS p
              WHERE p.post_id = c.target_key AND p.state = 'hidden')
          WHEN c.target_type = 'reply' THEN EXISTS (
              SELECT 1 FROM vetchium.hub_reply_texts AS r
              WHERE r.reply_id = c.target_key AND r.state = 'hidden')
          WHEN c.target_type = 'opening' THEN EXISTS (
              SELECT 1 FROM vetchium.org_openings AS o
              WHERE o.org_did = c.owner_did
                AND o.opening_number
                    = split_part(c.target_key, ':', 2)::integer
                AND o.moderation_hidden_at IS NOT NULL)
          ELSE true
      END)
    ORDER BY c.last_activity_at, c.case_id
    LIMIT sqlc.arg(batch)
    FOR UPDATE OF c SKIP LOCKED
)
DELETE FROM vetchium.moderation_cases AS c
USING batch
WHERE c.case_id = batch.case_id;

-- name: ListExpiredHubSentReportShards :many
SELECT DISTINCT country_shard_id
FROM vetchium.hub_sent_reports
WHERE created_at < now() - interval '24 hours';

-- name: PurgeExpiredHubSentReports :execrows
WITH batch AS MATERIALIZED (
    SELECT sent_report_id
    FROM vetchium.hub_sent_reports
    WHERE hub_sent_reports.country_shard_id = sqlc.arg(country_shard_id)
      AND created_at < now() - interval '24 hours'
    ORDER BY created_at
    LIMIT sqlc.arg(batch)
    FOR UPDATE SKIP LOCKED
)
DELETE FROM vetchium.hub_sent_reports AS s
USING batch
WHERE s.sent_report_id = batch.sent_report_id;
