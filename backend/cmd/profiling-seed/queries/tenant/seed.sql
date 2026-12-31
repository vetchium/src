-- The seeded Hub users of a tenant: how many, and the highest number in their
-- handles. The numbers are exactly 1..count when the two are equal.
-- name: SummarizeSeededHubUsers :one
SELECT
    count(*) AS seeded,
    coalesce(max(CASE WHEN right(handle, 11) ~ '^[0-9]{11}$'
        THEN right(handle, 11)::bigint END), 0)::bigint AS highest
FROM vetchium.hub_users
WHERE starts_with(handle, sqlc.arg(handle_prefix)::text);

-- The seeded Orgs of a tenant by domain, with their seeded user counts. A
-- user who accepted an invitation during a load run is not counted.
-- name: ListSeededOrgs :many
SELECT d.domain, count(u.org_user_id) AS users
FROM vetchium.org_domains AS d
LEFT JOIN vetchium.org_users AS u
    ON u.org_did = d.org_did AND starts_with(u.email_address, 'user')
WHERE right(d.domain, length(sqlc.arg(domain_suffix)::text))
    = sqlc.arg(domain_suffix)::text
GROUP BY d.domain;

-- A seeded Hub user is what a completed Hub signup leaves: an active user on
-- a plan, with the audit events of its creation and subscription. A paid plan
-- carries one year of billing period.
-- name: InsertHubUsers :exec
WITH inserted AS (
    INSERT INTO vetchium.hub_users (
        hub_user_did, handle, email_address, email_digest, display_name,
        password_hash, hub_user_state, preferred_language, resident_country,
        preferred_job_countries, hub_plan_oid, subscription_billing_interval,
        subscription_anchor_at, subscription_period_start,
        subscription_period_end, last_login_at
    )
    SELECT
        seed.hub_user_did, seed.handle, seed.email_address, seed.email_digest,
        seed.display_name, sqlc.arg(password_hash)::text, 'active', 'en-US',
        sqlc.arg(resident_country)::text,
        ARRAY[sqlc.arg(resident_country)::text],
        sqlc.arg(hub_plan_oid)::text,
        sqlc.narg(billing_interval)::vetchium.hub_billing_interval,
        CASE WHEN sqlc.narg(billing_interval)::vetchium.hub_billing_interval
            IS NULL THEN NULL ELSE now() END,
        CASE WHEN sqlc.narg(billing_interval)::vetchium.hub_billing_interval
            IS NULL THEN NULL ELSE now() END,
        CASE WHEN sqlc.narg(billing_interval)::vetchium.hub_billing_interval
            IS NULL THEN NULL ELSE now() + interval '1 year' END,
        now()
    FROM (
        SELECT
            unnest(sqlc.arg(hub_user_dids)::uuid[]) AS hub_user_did,
            unnest(sqlc.arg(handles)::text[]) AS handle,
            unnest(sqlc.arg(email_addresses)::text[]) AS email_address,
            unnest(sqlc.arg(email_digests)::bytea[]) AS email_digest,
            unnest(sqlc.arg(display_names)::text[]) AS display_name
    ) AS seed
    RETURNING hub_user_did, handle, hub_plan_oid
), subscription_audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, source, payload
    )
    SELECT
        sqlc.arg(tenant_id)::text, 'hub.subscription.created',
        'hub_subscription', hub_user_did::text, 'anonymous',
        'profiling-seed', jsonb_build_object('hub_plan_oid', hub_plan_oid)
    FROM inserted
)
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, source, payload
)
SELECT
    sqlc.arg(tenant_id)::text, 'hub.user.created', 'hub_user',
    hub_user_did::text, 'anonymous', 'profiling-seed',
    jsonb_build_object('handle', handle)
FROM inserted;

-- One remembered session, as the login API leaves it.
-- name: InsertHubSessions :exec
WITH session AS (
    INSERT INTO vetchium.hub_sessions (
        hub_user_did, session_token_hash, authenticated_at, created_at,
        expires_at, remembered
    )
    SELECT
        seed.hub_user_did, seed.session_token_hash, now(), now(),
        now() + interval '365 days', true
    FROM (
        SELECT
            unnest(sqlc.arg(hub_user_dids)::uuid[]) AS hub_user_did,
            unnest(sqlc.arg(session_token_hashes)::bytea[]) AS session_token_hash
    ) AS seed
    RETURNING hub_session_id, hub_user_did
)
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, actor_id, source,
    payload
)
SELECT
    sqlc.arg(tenant_id)::text, 'hub.session.created', 'hub_session',
    hub_session_id::text, 'hub_user', hub_user_did::text, 'profiling-seed',
    jsonb_build_object('remembered', true)
FROM session;

-- A seeded Org is what a completed Org signup leaves: an active Org on a
-- plan with its verified domain and the terms its first user accepted. The
-- caller inserts the Org users next.
-- name: InsertOrgs :exec
WITH org AS (
    INSERT INTO vetchium.orgs (
        org_did, display_name, country, default_language, org_state,
        org_plan_oid, org_billing_interval
    )
    SELECT
        seed.org_did, seed.display_name, sqlc.arg(country)::text, 'en-US',
        'active', sqlc.arg(org_plan_oid)::text,
        sqlc.narg(billing_interval)::vetchium.org_billing_interval
    FROM (
        SELECT
            unnest(sqlc.arg(org_dids)::uuid[]) AS org_did,
            unnest(sqlc.arg(display_names)::text[]) AS display_name
    ) AS seed
    RETURNING org_did
), domain AS (
    INSERT INTO vetchium.org_domains (
        org_did, domain, verification_token, last_verified_at,
        last_conclusive_at, next_check_at
    )
    SELECT
        seed.org_did, seed.domain, seed.verification_token, now(), now(),
        now() + interval '168 hours'
    FROM (
        SELECT
            unnest(sqlc.arg(org_dids)::uuid[]) AS org_did,
            unnest(sqlc.arg(domains)::text[]) AS domain,
            unnest(sqlc.arg(verification_tokens)::text[]) AS verification_token
    ) AS seed
    WHERE seed.org_did IN (SELECT org_did FROM org)
    RETURNING org_did
)
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, source, payload
)
SELECT
    sqlc.arg(tenant_id)::text, 'org.created', 'org', seed.org_did::text,
    'anonymous', 'profiling-seed',
    jsonb_build_object(
        'domain', seed.domain, 'org_plan_oid', sqlc.arg(org_plan_oid)::text
    )
FROM (
    SELECT
        unnest(sqlc.arg(org_dids)::uuid[]) AS org_did,
        unnest(sqlc.arg(domains)::text[]) AS domain
) AS seed
WHERE seed.org_did IN (SELECT org_did FROM domain);

-- Every Org user is active, holds every permission in the catalog, and has
-- one session. The user whose accepts_terms flag is true (the first generated
-- user of each Org) accepts the terms, as the signup requester does.
-- name: InsertOrgUsers :exec
WITH users AS (
    INSERT INTO vetchium.org_users (
        org_user_id, org_did, email_address, org_user_state,
        preferred_language, last_login_at
    )
    SELECT
        seed.org_user_id, seed.org_did, seed.email_address, 'active', 'en-US',
        now()
    FROM (
        SELECT
            unnest(sqlc.arg(org_user_ids)::uuid[]) AS org_user_id,
            unnest(sqlc.arg(org_dids)::uuid[]) AS org_did,
            unnest(sqlc.arg(email_addresses)::text[]) AS email_address
    ) AS seed
    RETURNING org_user_id, org_did
), passwords AS (
    INSERT INTO vetchium.org_user_passwords (org_user_id, password_hash)
    SELECT org_user_id, sqlc.arg(password_hash)::text
    FROM users
    RETURNING org_user_id
), permissions AS (
    INSERT INTO vetchium.org_user_permissions (org_user_id, permission)
    SELECT users.org_user_id, catalog.permission
    FROM users
    CROSS JOIN vetchium.org_permission_catalog AS catalog
    RETURNING org_user_id
), terms AS (
    INSERT INTO vetchium.org_terms_acceptances (
        org_did, terms_version, accepted_by, accepted_at
    )
    SELECT users.org_did, sqlc.arg(terms_version)::text, users.org_user_id, now()
    FROM users
    JOIN (
        SELECT
            unnest(sqlc.arg(org_user_ids)::uuid[]) AS org_user_id,
            unnest(sqlc.arg(accepts_terms)::boolean[]) AS accepts_terms
    ) AS flags ON flags.org_user_id = users.org_user_id
    WHERE flags.accepts_terms
    RETURNING org_did
), sessions AS (
    INSERT INTO vetchium.org_sessions (
        org_user_id, session_token_hash, authenticated_at, created_at,
        expires_at
    )
    SELECT
        seed.org_user_id, seed.session_token_hash, now(), now(),
        now() + interval '365 days'
    FROM (
        SELECT
            unnest(sqlc.arg(org_user_ids)::uuid[]) AS org_user_id,
            unnest(sqlc.arg(session_token_hashes)::bytea[]) AS session_token_hash
    ) AS seed
    RETURNING org_session_id, org_user_id
), user_audit AS (
    INSERT INTO vetchium.audit_events (
        tenant_id, action, entity_type, entity_id, actor_type, source, payload
    )
    SELECT
        sqlc.arg(tenant_id)::text, 'org_user.created', 'org_user',
        org_user_id::text, 'anonymous', 'profiling-seed',
        jsonb_build_object(
            'org_did', org_did,
            'permissions', (
                SELECT jsonb_agg(catalog.permission ORDER BY catalog.permission)
                FROM vetchium.org_permission_catalog AS catalog
            )
        )
    FROM users
)
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, actor_id, source,
    payload
)
SELECT
    sqlc.arg(tenant_id)::text, 'org.session.created', 'org_session',
    org_session_id::text, 'org_user', org_user_id::text, 'profiling-seed',
    '{}'::jsonb
FROM sessions;

-- Pending invitations of one Org, sent by its first user, with no permission
-- and no email.
-- name: InsertOrgInvitations :exec
WITH org AS (
    SELECT u.org_did, u.org_user_id
    FROM vetchium.org_domains AS d
    JOIN vetchium.org_users AS u ON u.org_did = d.org_did
    WHERE d.domain = sqlc.arg(domain)::text
      AND u.email_address = 'user1@' || d.domain
), inserted AS (
    INSERT INTO vetchium.org_user_invitations (
        org_did, email_address, token_hash, invited_by, expires_at
    )
    SELECT org.org_did, seed.email_address, seed.token_hash, org.org_user_id,
        now() + interval '365 days'
    FROM org
    CROSS JOIN (
        SELECT
            unnest(sqlc.arg(email_addresses)::text[]) AS email_address,
            unnest(sqlc.arg(token_hashes)::bytea[]) AS token_hash
    ) AS seed
    ON CONFLICT DO NOTHING
    RETURNING org_invitation_id, org_did
)
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, source, payload
)
SELECT
    sqlc.arg(tenant_id)::text, 'org_user.invited', 'org_user_invitation',
    org_invitation_id::text, 'anonymous', 'profiling-seed',
    jsonb_build_object('org_did', org_did)
FROM inserted;

-- name: InsertAccountCountryShards :exec
INSERT INTO vetchium.account_country_shards (
    account_did, principal_type, country_shard_id
)
SELECT
    unnest(sqlc.arg(account_dids)::uuid[]),
    unnest(sqlc.arg(principal_types)::text[]),
    unnest(sqlc.arg(country_shard_ids)::integer[])
ON CONFLICT (account_did) DO NOTHING;
