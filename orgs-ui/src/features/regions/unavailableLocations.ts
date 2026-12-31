import type { RegionTable } from "@vetchium/portal-ui/regions";

/**
 * The locations of the tenants that did not answer, so that no screen names a
 * tenant (CS-GEN-004). `null` when the region table lacks one of them: the
 * caller then names none rather than only some.
 */
export function unavailableLocations(
  table: RegionTable,
  tenantIds: readonly string[],
): string[] | null {
  const locations = new Set<string>();
  for (const tenantId of tenantIds) {
    const region = table.tenants.find((entry) => entry.tenantId === tenantId);
    if (region === undefined) return null;
    locations.add(region.location);
  }
  return [...locations];
}
