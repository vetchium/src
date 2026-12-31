-- name: CountSeededHandles :one
SELECT count(*) AS seeded
FROM vetchium.hub_profile_slugs
WHERE kind = 'handle'
  AND starts_with(slug, sqlc.arg(handle_prefix)::text);

-- name: CountSeededOrgDomains :one
SELECT count(*) AS seeded
FROM vetchium.org_domains
WHERE right(domain, length(sqlc.arg(domain_suffix)::text))
    = sqlc.arg(domain_suffix)::text;

-- name: FindCountryShard :one
SELECT country_shard_id
FROM vetchium.country_shards
WHERE data_country = sqlc.arg(data_country)
  AND tenant_id = sqlc.arg(tenant_id);

-- A seeded Hub principal is what the reserve and activate commands leave: an
-- active principal at directory version 2, its handle, its active account
-- email claim, and one audit event for each command.
-- name: InsertHubPrincipals :exec
WITH principal AS (
    INSERT INTO vetchium.hub_principals (
        hub_user_did, country_shard_id, state, directory_version,
        provisioning_operation_id, activated_at
    )
    SELECT
        seed.hub_user_did, sqlc.arg(country_shard_id)::integer, 'active', 2,
        seed.reserve_command_id, now()
    FROM (
        SELECT
            unnest(sqlc.arg(hub_user_dids)::uuid[]) AS hub_user_did,
            unnest(sqlc.arg(reserve_command_ids)::uuid[]) AS reserve_command_id
    ) AS seed
    RETURNING hub_user_did
), handle AS (
    INSERT INTO vetchium.hub_profile_slugs (slug, hub_user_did, kind)
    SELECT seed.handle, seed.hub_user_did, 'handle'
    FROM (
        SELECT
            unnest(sqlc.arg(hub_user_dids)::uuid[]) AS hub_user_did,
            unnest(sqlc.arg(handles)::text[]) AS handle
    ) AS seed
    WHERE seed.hub_user_did IN (SELECT hub_user_did FROM principal)
    RETURNING hub_user_did
), claim AS (
    INSERT INTO vetchium.hub_account_email_claims (
        email_digest, hub_user_did, state, command_id
    )
    SELECT seed.email_digest, seed.hub_user_did, 'active',
        seed.reserve_command_id
    FROM (
        SELECT
            unnest(sqlc.arg(hub_user_dids)::uuid[]) AS hub_user_did,
            unnest(sqlc.arg(email_digests)::bytea[]) AS email_digest,
            unnest(sqlc.arg(reserve_command_ids)::uuid[]) AS reserve_command_id
    ) AS seed
    WHERE seed.hub_user_did IN (SELECT hub_user_did FROM principal)
    RETURNING hub_user_did
), reserved AS (
    INSERT INTO vetchium.global_audit_events (
        action, entity_type, entity_id, actor_tenant_id, command_id, payload
    )
    SELECT
        'global_directory.hub_principal_reserved', 'hub_principal',
        seed.hub_user_did::text, sqlc.arg(tenant_id)::text,
        seed.reserve_command_id, seed.reserved_payload::jsonb
    FROM (
        SELECT
            unnest(sqlc.arg(hub_user_dids)::uuid[]) AS hub_user_did,
            unnest(sqlc.arg(reserve_command_ids)::uuid[]) AS reserve_command_id,
            unnest(sqlc.arg(reserved_payloads)::text[]) AS reserved_payload
    ) AS seed
    WHERE seed.hub_user_did IN (SELECT hub_user_did FROM principal)
)
INSERT INTO vetchium.global_audit_events (
    action, entity_type, entity_id, actor_tenant_id, command_id, payload
)
SELECT
    'global_directory.hub_principal_activated', 'hub_principal',
    seed.hub_user_did::text, sqlc.arg(tenant_id)::text,
    seed.activate_command_id, seed.activated_payload::jsonb
FROM (
    SELECT
        unnest(sqlc.arg(hub_user_dids)::uuid[]) AS hub_user_did,
        unnest(sqlc.arg(activate_command_ids)::uuid[]) AS activate_command_id,
        unnest(sqlc.arg(activated_payloads)::text[]) AS activated_payload
) AS seed
WHERE seed.hub_user_did IN (SELECT hub_user_did FROM handle)
  AND seed.hub_user_did IN (SELECT hub_user_did FROM claim);

-- The Org counterpart: an active principal at directory version 2 and its
-- one domain.
-- name: InsertOrgPrincipals :exec
WITH principal AS (
    INSERT INTO vetchium.org_principals (
        org_did, country_shard_id, state, directory_version,
        provisioning_operation_id, activated_at
    )
    SELECT
        seed.org_did, sqlc.arg(country_shard_id)::integer, 'active', 2,
        seed.reserve_command_id, now()
    FROM (
        SELECT
            unnest(sqlc.arg(org_dids)::uuid[]) AS org_did,
            unnest(sqlc.arg(reserve_command_ids)::uuid[]) AS reserve_command_id
    ) AS seed
    RETURNING org_did
), domain AS (
    INSERT INTO vetchium.org_domains (domain, org_did)
    SELECT seed.domain, seed.org_did
    FROM (
        SELECT
            unnest(sqlc.arg(org_dids)::uuid[]) AS org_did,
            unnest(sqlc.arg(domains)::text[]) AS domain
    ) AS seed
    WHERE seed.org_did IN (SELECT org_did FROM principal)
    RETURNING org_did
), reserved AS (
    INSERT INTO vetchium.global_audit_events (
        action, entity_type, entity_id, actor_tenant_id, command_id, payload
    )
    SELECT
        'global_directory.org_principal_reserved', 'org_principal',
        seed.org_did::text, sqlc.arg(tenant_id)::text,
        seed.reserve_command_id, seed.reserved_payload::jsonb
    FROM (
        SELECT
            unnest(sqlc.arg(org_dids)::uuid[]) AS org_did,
            unnest(sqlc.arg(reserve_command_ids)::uuid[]) AS reserve_command_id,
            unnest(sqlc.arg(reserved_payloads)::text[]) AS reserved_payload
    ) AS seed
    WHERE seed.org_did IN (SELECT org_did FROM principal)
)
INSERT INTO vetchium.global_audit_events (
    action, entity_type, entity_id, actor_tenant_id, command_id, payload
)
SELECT
    'global_directory.org_principal_activated', 'org_principal',
    seed.org_did::text, sqlc.arg(tenant_id)::text,
    seed.activate_command_id, seed.activated_payload::jsonb
FROM (
    SELECT
        unnest(sqlc.arg(org_dids)::uuid[]) AS org_did,
        unnest(sqlc.arg(activate_command_ids)::uuid[]) AS activate_command_id,
        unnest(sqlc.arg(activated_payloads)::text[]) AS activated_payload
) AS seed
WHERE seed.org_did IN (SELECT org_did FROM domain);

-- The number of every seeded Hub user and Org of one tenant.
-- name: ListSeededAccountShards :many
SELECT p.hub_user_did AS account_did, 'hub_user'::text AS principal_type,
    p.country_shard_id
FROM vetchium.hub_principals AS p
JOIN vetchium.hub_profile_slugs AS s ON s.hub_user_did = p.hub_user_did
WHERE s.kind = 'handle'
  AND starts_with(s.slug, sqlc.arg(handle_prefix)::text)
UNION ALL
SELECT p.org_did, 'org'::text, p.country_shard_id
FROM vetchium.org_principals AS p
JOIN vetchium.org_domains AS d ON d.org_did = p.org_did
WHERE right(d.domain, length(sqlc.arg(domain_suffix)::text))
    = sqlc.arg(domain_suffix)::text;
