-- name: ResolveOrgDomain :one
SELECT
    p.org_did,
    d.domain,
    p.country_shard_id,
    c.version AS country_shard_version
FROM vetchium.org_domains AS d
INNER JOIN vetchium.org_principals AS p
    ON p.org_did = d.org_did
INNER JOIN vetchium.country_shards AS c
    ON c.country_shard_id = p.country_shard_id
WHERE d.domain = sqlc.arg(domain)
  AND d.released_at IS NULL
  AND p.state = 'active';

-- Sign-in only: a released domain still finds its last Org while no other
-- active Org holds it. Every other lookup reads a released domain as free.
-- name: ResolveOrgSignInDomain :one
SELECT
    p.org_did,
    d.domain,
    p.country_shard_id,
    c.version AS country_shard_version
FROM vetchium.org_domains AS d
INNER JOIN vetchium.org_principals AS p
    ON p.org_did = d.org_did
INNER JOIN vetchium.country_shards AS c
    ON c.country_shard_id = p.country_shard_id
WHERE d.domain = sqlc.arg(domain)
  AND p.state = 'active'
ORDER BY d.released_at IS NOT NULL
LIMIT 1;

-- name: ResolveOrgPrincipal :one
SELECT p.org_did, p.country_shard_id, c.version AS country_shard_version
FROM vetchium.org_principals AS p
INNER JOIN vetchium.country_shards AS c
    ON c.country_shard_id = p.country_shard_id
WHERE p.org_did = sqlc.arg(org_did)
  AND p.state = 'active';

-- name: GetOrgPrincipalShard :one
SELECT p.country_shard_id, c.tenant_id
FROM vetchium.org_principals AS p
INNER JOIN vetchium.country_shards AS c
    ON c.country_shard_id = p.country_shard_id
WHERE p.org_did = sqlc.arg(org_did);

-- name: ReserveOrgPrincipal :one
WITH principal AS (
    INSERT INTO vetchium.org_principals (
        org_did, country_shard_id, state, provisioning_operation_id,
        provisioning_expires_at
    ) VALUES (
        sqlc.arg(org_did), sqlc.arg(country_shard_id), 'provisioning',
        sqlc.arg(command_id), sqlc.arg(provisioning_expires_at)
    )
    RETURNING org_did, country_shard_id, directory_version, state
), claimed AS (
    INSERT INTO vetchium.org_domains (domain, org_did)
    SELECT sqlc.arg(domain), org_did FROM principal
    RETURNING domain
)
SELECT
    p.org_did, c.domain, p.country_shard_id,
    shard.version AS country_shard_version, p.directory_version, p.state
FROM principal AS p
INNER JOIN vetchium.country_shards AS shard
    ON shard.country_shard_id = p.country_shard_id
CROSS JOIN claimed AS c;

-- The activated Org now holds its domain, so the last Org of the domain
-- loses its released row.
-- name: ActivateOrgPrincipal :one
WITH activated AS (
    UPDATE vetchium.org_principals AS principal
    SET state = 'active', provisioning_expires_at = NULL,
        activated_at = now(), updated_at = now(),
        directory_version = principal.directory_version + 1
    WHERE principal.org_did = sqlc.arg(org_did)
      AND principal.state = 'provisioning'
      AND principal.provisioning_expires_at > now()
    RETURNING principal.org_did, principal.directory_version
), superseded AS (
    DELETE FROM vetchium.org_domains AS previous
    USING activated, vetchium.org_domains AS own
    WHERE own.org_did = activated.org_did
      AND previous.domain = own.domain
      AND previous.org_did <> own.org_did
      AND previous.released_at IS NOT NULL
)
SELECT org_did, directory_version FROM activated;

-- name: LockOrgPrincipal :one
SELECT
    p.org_did,
    p.state,
    d.domain
FROM vetchium.org_principals AS p
LEFT JOIN vetchium.org_domains AS d
    ON d.org_did = p.org_did AND d.released_at IS NULL
WHERE p.org_did = sqlc.arg(org_did)
FOR UPDATE OF p;

-- Orders the claims and releases of one domain. Without it a claim that waits
-- for a release in progress leaves the released row that it must delete, and
-- two claims can deadlock on each other's rows.
-- name: LockOrgDomain :exec
SELECT pg_advisory_xact_lock(
    hashtextextended('org-domain:' || sqlc.arg(domain)::text, 0)
);

-- An active Org takes a domain: its own released row is used again, and the
-- released row of another Org goes. A unique violation means that another Org
-- holds the domain, and then nothing changes.
-- name: ClaimOrgDomainRow :exec
WITH superseded AS (
    DELETE FROM vetchium.org_domains AS previous
    WHERE previous.domain = sqlc.arg(domain)
      AND previous.org_did <> sqlc.arg(org_did)
      AND previous.released_at IS NOT NULL
)
INSERT INTO vetchium.org_domains (domain, org_did)
VALUES (sqlc.arg(domain), sqlc.arg(org_did))
ON CONFLICT (org_did) DO UPDATE
SET domain = EXCLUDED.domain, released_at = NULL;

-- name: MarkOrgDomainReleased :execrows
UPDATE vetchium.org_domains
SET released_at = now()
WHERE org_did = sqlc.arg(org_did)
  AND domain = sqlc.arg(domain)
  AND released_at IS NULL;

-- name: RecordOrgDomainChange :one
UPDATE vetchium.org_principals
SET directory_version = directory_version + 1,
    updated_at = now()
WHERE org_did = sqlc.arg(org_did)
RETURNING directory_version;

-- name: GetOrgPrincipalCommandView :one
SELECT
    p.org_did,
    d.domain,
    p.country_shard_id,
    c.version AS country_shard_version,
    p.state
FROM vetchium.org_principals AS p
INNER JOIN vetchium.country_shards AS c
    ON c.country_shard_id = p.country_shard_id
LEFT JOIN vetchium.org_domains AS d
    ON d.org_did = p.org_did AND d.released_at IS NULL
WHERE p.org_did = sqlc.arg(org_did);

-- The coordinator reaps a reservation its home tenant never activated. The
-- audit event names that tenant, whose signup the reservation belonged to.
-- name: ReapExpiredOrgPrincipalReservations :one
WITH candidates AS MATERIALIZED (
    SELECT org_did, country_shard_id, provisioning_operation_id
    FROM vetchium.org_principals
    WHERE state = 'provisioning'
      AND provisioning_expires_at <= now()
    ORDER BY provisioning_expires_at
    FOR UPDATE SKIP LOCKED
    LIMIT 100
), deleted_domains AS (
    DELETE FROM vetchium.org_domains AS domain
    USING candidates
    WHERE domain.org_did = candidates.org_did
    RETURNING domain.org_did, domain.domain
), deleted AS (
    DELETE FROM vetchium.org_principals AS principal
    USING candidates
    WHERE principal.org_did = candidates.org_did
      AND EXISTS (
          SELECT 1 FROM deleted_domains
          WHERE deleted_domains.org_did = principal.org_did
      )
    RETURNING principal.org_did
), audit AS (
    INSERT INTO vetchium.global_audit_events (
        action, entity_type, entity_id, actor_tenant_id, command_id, payload
    )
    SELECT
        'global_directory.org_principal_reservation_expired',
        'org_principal',
        c.org_did::text,
        shard.tenant_id,
        c.provisioning_operation_id,
        jsonb_build_object(
            'schema_version', 1,
            'actor', 'global-coordinator',
            'released_domain', d.domain
        )
    FROM candidates AS c
    JOIN deleted AS removed ON removed.org_did = c.org_did
    JOIN deleted_domains AS d ON d.org_did = c.org_did
    JOIN vetchium.country_shards AS shard
        ON shard.country_shard_id = c.country_shard_id
)
SELECT count(*) FROM deleted;
