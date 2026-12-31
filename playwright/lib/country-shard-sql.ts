// A row that a test writes straight to a tenant database names the
// country_shard of the account that owns it. Each helper is a SQL expression
// for one.

export function hubShardSQL(didSQL: string): string {
  return `(SELECT country_shard_id FROM vetchium.hub_users WHERE hub_user_did = ${didSQL})`;
}

export function orgShardSQL(didSQL: string): string {
  return `(SELECT country_shard_id FROM vetchium.orgs WHERE org_did = ${didSQL})`;
}

const defaultCountry = { deu: "DE", ind1: "IN", sgp: "SG", usa1: "US" };

/** For a row of no existing account: the tenant's default country. */
export function tenantShardSQL(tenant: keyof typeof defaultCountry): string {
  return `(SELECT country_shard_id FROM vetchium.country_shards WHERE data_country = '${defaultCountry[tenant]}' AND tenant_id = '${tenant}')`;
}
