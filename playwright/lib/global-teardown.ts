import { removeTestCountryShards } from "./admin-db.ts";

/** Drops the country_shards that tests added for tenants that do not exist, so
 * `country-shards check` still passes on a reused stack. */
export default function globalTeardown(): void {
  removeTestCountryShards();
}
