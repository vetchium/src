-- name: ListStoredCountryShards :many
SELECT country_shard_id, data_country, tenant_id, version
FROM vetchium.country_shards
ORDER BY country_shard_id;

-- name: StoreCountryShards :execrows
-- Writes the directory's answer, never lowering a stored version, and audits
-- the rows that changed.
WITH changed AS (
    INSERT INTO vetchium.country_shards (
        country_shard_id, data_country, tenant_id, version
    )
    SELECT i.country_shard_id, i.data_country, i.tenant_id, i.version
    FROM jsonb_to_recordset(sqlc.arg(shards)::jsonb) AS i(
        country_shard_id integer, data_country text, tenant_id text,
        version bigint
    )
    ON CONFLICT (country_shard_id) DO UPDATE
    SET tenant_id = excluded.tenant_id, version = excluded.version
    WHERE country_shards.version < excluded.version
    RETURNING country_shard_id
)
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, actor_id,
    source, payload
)
SELECT
    sqlc.arg(tenant_id), 'country_shards.refreshed', 'country_shards',
    sqlc.arg(tenant_id), 'worker', sqlc.arg(process)::text,
    sqlc.arg(process)::text,
    jsonb_build_object(
        'schema_version', 1,
        'country_shard_ids', jsonb_agg(country_shard_id ORDER BY country_shard_id)
    )
FROM changed
HAVING count(*) > 0;

-- name: GetAccountCountryShard :one
-- A local account answers from its own row, a looked-up account from the
-- stored directory answer.
SELECT country_shard_id
FROM vetchium.hub_users
WHERE sqlc.arg(principal_type)::text = 'hub_user'
  AND hub_user_did = sqlc.arg(account_did)
  AND hub_user_state <> 'provisioning'
UNION ALL
SELECT country_shard_id
FROM vetchium.orgs
WHERE sqlc.arg(principal_type)::text = 'org'
  AND org_did = sqlc.arg(account_did)
  AND org_state <> 'provisioning'
UNION ALL
SELECT country_shard_id
FROM vetchium.account_country_shards
WHERE account_did = sqlc.arg(account_did)
  AND principal_type = sqlc.arg(principal_type)::text
LIMIT 1;

-- name: RememberAccountCountryShard :exec
-- Only an answer of the directory may reach this.
INSERT INTO vetchium.account_country_shards (
    account_did, principal_type, country_shard_id
) VALUES (
    sqlc.arg(account_did), sqlc.arg(principal_type),
    sqlc.arg(country_shard_id)
)
ON CONFLICT (account_did) DO UPDATE
SET country_shard_id = excluded.country_shard_id
WHERE account_country_shards.country_shard_id <> excluded.country_shard_id;

-- name: ForgetAccountCountryShard :exec
DELETE FROM vetchium.account_country_shards
WHERE account_did = sqlc.arg(account_did);

-- name: GetLocalProfileSlug :one
-- What the directory would answer for a handle or alias of a local account.
SELECT hub_user_did, (handle = sqlc.arg(slug)::text)::boolean AS is_handle,
    country_shard_id
FROM vetchium.hub_users
WHERE (handle = sqlc.arg(slug)::text OR profile_alias = sqlc.arg(slug)::text)
  AND hub_user_state <> 'provisioning';

-- name: GetLocalOrgDomain :one
-- What the directory would answer for a domain of a local Org.
SELECT o.org_did, o.country_shard_id
FROM vetchium.org_domains AS d
JOIN vetchium.orgs AS o
  ON o.org_did = d.org_did AND o.country_shard_id = d.country_shard_id
WHERE d.domain = sqlc.arg(domain)::text
  AND d.domain_state IN ('verified', 'failing', 'releasing')
  AND o.org_state <> 'provisioning';
