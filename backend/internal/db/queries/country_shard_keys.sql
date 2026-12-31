-- name: GetCountryShardKey :one
SELECT sealed_key
FROM vetchium.country_shard_keys
WHERE portal = sqlc.arg(portal)
  AND country_shard_id = sqlc.arg(country_shard_id);

-- name: CreateCountryShardKey :execrows
-- A key is never replaced: of two processes that create one number's key, one
-- row stays, and both read it in a later statement.
WITH created AS (
    INSERT INTO vetchium.country_shard_keys (
        portal, sealed_key, country_shard_id
    ) VALUES (
        sqlc.arg(portal), sqlc.arg(sealed_key), sqlc.arg(country_shard_id)
    )
    ON CONFLICT (portal, country_shard_id) DO NOTHING
    RETURNING portal, country_shard_id
)
INSERT INTO vetchium.audit_events (
    tenant_id, action, entity_type, entity_id, actor_type, actor_id,
    source, payload
)
SELECT
    sqlc.arg(tenant_id), 'country_shard_key.created', 'country_shard_key',
    created.portal || ':' || created.country_shard_id::text,
    'service', sqlc.arg(process)::text, sqlc.arg(process)::text,
    jsonb_build_object('schema_version', 1, 'portal', created.portal)
FROM created;
