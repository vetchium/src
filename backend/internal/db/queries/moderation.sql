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

-- What names each case's target in a list row: the owner's handle or domain,
-- an Article's or an Opening's title, and the first part of a post's or a
-- reply's words.
-- name: GetModerationCaseTargets :many
SELECT c.case_id, COALESCE(u.handle, '')::text AS handle,
    COALESCE(d.domain::text, '')::text AS domain,
    COALESCE(v.title, content.title, '')::text AS title,
    left(COALESCE(p.body, r.body, ''), 200)::text AS excerpt
FROM vetchium.moderation_cases AS c
LEFT JOIN vetchium.hub_users AS u
    ON u.hub_user_did = c.owner_did
    AND c.target_type IN ('post', 'reply', 'article', 'hub_user')
LEFT JOIN vetchium.org_domains AS d
    ON d.org_did = c.owner_did AND c.target_type IN ('opening', 'org')
LEFT JOIN vetchium.hub_posts AS p
    ON p.post_id = c.target_key AND c.target_type = 'post'
LEFT JOIN vetchium.hub_reply_texts AS r
    ON r.reply_id = c.target_key AND c.target_type = 'reply'
LEFT JOIN vetchium.hub_articles AS a
    ON a.article_id = c.target_key AND c.target_type = 'article'
LEFT JOIN vetchium.hub_article_versions AS v
    ON v.article_id = a.article_id AND v.version = a.latest_version
LEFT JOIN vetchium.org_openings AS o
    ON c.target_type = 'opening' AND o.org_did = c.owner_did
    AND c.target_key = o.org_did::text || ':' || o.opening_number::text
LEFT JOIN vetchium.org_opening_contents AS content
    ON content.org_opening_id = o.org_opening_id AND content.slot = 'live'
WHERE c.case_id = ANY(sqlc.arg(case_ids)::uuid[]);

-- The reads of a case's target follow, in any state (MOD-CAS-004). Each finds
-- the target by its owner's DID. No row means that nothing is stored.

-- name: GetModerationPostTarget :one
SELECT p.state, p.body, p.tag_oids, p.created_at
FROM vetchium.hub_posts AS p
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(owner_did)
  AND p.kind <> 'repeat';

-- The newest version of an Article, with the state of its post.
-- name: GetModerationArticleTarget :one
SELECT p.state AS post_state, v.title, v.body, v.tag_oids,
    a.first_published_at
FROM vetchium.hub_articles AS a
JOIN vetchium.hub_posts AS p ON p.post_id = a.article_id
JOIN vetchium.hub_article_versions AS v
    ON v.article_id = a.article_id AND v.version = a.latest_version
WHERE a.article_id = sqlc.arg(article_id)
  AND a.author_hub_user_did = sqlc.arg(owner_did);

-- name: GetModerationReplyTarget :one
SELECT r.state, r.body, r.created_at
FROM vetchium.hub_reply_texts AS r
WHERE r.reply_id = sqlc.arg(reply_id)
  AND r.author_hub_user_did = sqlc.arg(owner_did)
  AND r.state <> 'pending';

-- The content that applicants see, as common.OpeningContent.
-- name: GetModerationOpeningTarget :one
SELECT o.moderation_deleted_at, o.first_published_at,
    jsonb_strip_nulls(jsonb_build_object(
        'title', c.title,
        'description', c.description,
        'language', c.language,
        'employing_country', c.employing_country,
        'work_arrangement', c.work_arrangement,
        'location_details', c.location_details,
        'remote_eligibility', CASE
            WHEN c.remote_eligibility IS NULL THEN NULL
            ELSE jsonb_strip_nulls(jsonb_build_object(
                'kind', c.remote_eligibility,
                'countries', c.remote_countries)) END,
        'employment_type', c.employment_type,
        'positions', c.positions,
        'experience_years', CASE WHEN c.experience_min IS NULL
            AND c.experience_max IS NULL THEN NULL
            ELSE jsonb_strip_nulls(jsonb_build_object(
                'min', c.experience_min,
                'max', c.experience_max)) END,
        'minimum_education', c.minimum_education,
        'salary', CASE WHEN c.salary_currency IS NULL THEN NULL
            ELSE jsonb_build_object('currency', c.salary_currency,
                'min', c.salary_min, 'max', c.salary_max,
                'period', c.salary_period) END,
        'questions', c.questions,
        'tags', c.tag_oids
    ))::text AS content_json
FROM vetchium.org_openings AS o
JOIN vetchium.org_opening_contents AS c
    ON c.org_opening_id = o.org_opening_id AND c.slot = 'live'
WHERE o.org_did = sqlc.arg(owner_did)
  AND o.opening_number = sqlc.arg(opening_number)::integer;

-- name: GetModerationHubUserAccount :one
SELECT u.handle, u.display_name, u.hub_user_state, u.hub_plan_oid,
    picture.object_id AS picture_object_id
FROM vetchium.hub_users AS u
LEFT JOIN vetchium.hub_profile_picture_objects AS picture
    ON picture.hub_user_did = u.hub_user_did AND picture.state = 'active'
WHERE u.hub_user_did = sqlc.arg(owner_did);

-- name: GetModerationOrgAccount :one
SELECT d.domain, org.display_name, org.org_state, org.org_plan_oid,
    logo.object_id AS logo_object_id
FROM vetchium.orgs AS org
JOIN vetchium.org_domains AS d ON d.org_did = org.org_did
LEFT JOIN vetchium.org_logo_objects AS logo
    ON logo.org_did = org.org_did AND logo.state = 'active'
WHERE org.org_did = sqlc.arg(owner_did);

-- The reads of what an administrator's reference names (MOD-CAS-006), in any
-- state that someone could once read. address is a handle or an active alias,
-- whose forms are disjoint.

-- name: FindCaseHubUser :one
SELECT u.hub_user_did, u.country_shard_id
FROM vetchium.hub_users AS u
WHERE (u.handle = sqlc.arg(address)::text
    OR u.profile_alias = sqlc.arg(address)::text)
  AND u.hub_user_state <> 'provisioning';

-- A timeline post, a quote post, or the post of an Article.
-- name: FindCasePost :one
SELECT p.kind, p.country_shard_id
FROM vetchium.hub_posts AS p
WHERE p.post_id = sqlc.arg(post_id)
  AND p.author_hub_user_did = sqlc.arg(owner_did)
  AND p.kind <> 'repeat';

-- name: FindCaseArticle :one
SELECT a.article_id, a.country_shard_id
FROM vetchium.hub_articles AS a
WHERE a.author_hub_user_did = sqlc.arg(owner_did)
  AND a.slug = sqlc.arg(slug)::text
  AND a.state <> 'draft';

-- A reply's words are at its author's tenant; the address of its URL names
-- the post's owner, who can be homed elsewhere.
-- name: FindCaseReply :one
SELECT r.author_hub_user_did, r.country_shard_id
FROM vetchium.hub_reply_texts AS r
WHERE r.reply_id = sqlc.arg(reply_id)
  AND (sqlc.narg(post_id)::text IS NULL
    OR r.post_id = sqlc.narg(post_id)::text)
  AND r.state <> 'pending';

-- The Org that holds the domain now, or else the one that held it last.
-- name: FindCaseOrg :one
SELECT org.org_did, org.country_shard_id
FROM vetchium.org_domains AS d
JOIN vetchium.orgs AS org ON org.org_did = d.org_did
WHERE d.domain = sqlc.arg(domain)
  AND org.org_state <> 'provisioning'
ORDER BY (d.domain_state IN ('verified', 'failing', 'releasing')) DESC,
    d.updated_at DESC
LIMIT 1;

-- A draft or a discarded Opening is never a target (MOD-OPN-001).
-- name: FindCaseOpening :one
SELECT o.opening_number
FROM vetchium.org_openings AS o
WHERE o.org_did = sqlc.arg(owner_did)
  AND o.opening_number = sqlc.arg(opening_number)::integer
  AND o.opening_state IN ('published', 'paused', 'closed', 'expired');

-- The case of a target that has no report yet (MOD-CAS-006). It starts
-- closed. An existing case changes nothing and needs no audit event.
-- name: OpenModerationCase :one
WITH opened AS (
    INSERT INTO vetchium.moderation_cases (
        case_id, target_type, target_key, owner_did
    )
    VALUES (
        sqlc.arg(case_id), sqlc.arg(target_type), sqlc.arg(target_key),
        sqlc.arg(owner_did)
    )
    ON CONFLICT (target_type, target_key) DO NOTHING
    RETURNING case_id, target_type
), audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, actor_id,
        source, payload
    )
    SELECT sqlc.arg(tenant_id), 'admin.moderation-case.opened',
        'moderation_case', opened.case_id::text, 'admin',
        sqlc.arg(actor_admin_user_id)::uuid::text, 'admin-api',
        jsonb_build_object('target_type', opened.target_type)
    FROM opened
    RETURNING audit_event_id
)
SELECT (SELECT count(*) FROM opened) AS opened_rows,
    (SELECT count(*) FROM audit) AS audit_rows;

-- name: GetModerationCaseIDByTarget :one
SELECT case_id
FROM vetchium.moderation_cases
WHERE target_type = sqlc.arg(target_type)
  AND target_key = sqlc.arg(target_key);
