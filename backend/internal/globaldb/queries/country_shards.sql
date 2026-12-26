-- name: ListCountryShards :many
SELECT country_shard_id, data_country, tenant_id, version
FROM vetchium.country_shards
ORDER BY country_shard_id;

-- A pair that exists is skipped before the insert, not by ON CONFLICT, which
-- would spend a number on every run.
-- name: AddCountryShards :one
WITH wanted AS (
    SELECT countries.data_country, tenants.tenant_id, countries.position
    FROM unnest(sqlc.arg(data_countries)::text[])
        WITH ORDINALITY AS countries (data_country, position)
    INNER JOIN unnest(sqlc.arg(tenant_ids)::text[])
        WITH ORDINALITY AS tenants (tenant_id, position)
        ON countries.position = tenants.position
),
added AS (
    INSERT INTO vetchium.country_shards (data_country, tenant_id)
    SELECT w.data_country, w.tenant_id
    FROM wanted AS w
    WHERE NOT EXISTS (
        SELECT 1
        FROM vetchium.country_shards AS existing
        WHERE existing.data_country = w.data_country
          AND existing.tenant_id = w.tenant_id
    )
    ORDER BY w.position
    RETURNING country_shard_id, data_country, tenant_id
),
audited AS (
    INSERT INTO vetchium.global_audit_events (
        action, entity_type, entity_id, actor_tenant_id, payload
    )
    SELECT
        'global_directory.country_shard.added', 'country_shard',
        a.country_shard_id::text, a.tenant_id,
        jsonb_build_object(
            'schema_version', 1, 'actor', 'operator',
            'country_shard_id', a.country_shard_id,
            'data_country', a.data_country, 'tenant_id', a.tenant_id
        )
    FROM added AS a
    RETURNING 1
)
SELECT count(*) FROM audited;
