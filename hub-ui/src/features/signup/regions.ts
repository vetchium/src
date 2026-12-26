import { findRegion } from "@vetchium/portal-ui/region-selection";
import { countryTenants, type PortalRegion } from "@vetchium/portal-ui/regions";
import { regionTable } from "../../app/regions";

/** Regions that hold the data of `country` and accept Hub signup, the
 * preferred one first. The destination region still decides admission; this
 * only avoids offering a region whose compiled-in policy would refuse. */
export function eligibleRegions(
  country: string | undefined,
): readonly PortalRegion[] {
  return countryTenants(regionTable, country).flatMap((tenantId) => {
    const region = findRegion(regionTable, tenantId);
    return region?.hubSignupEnabled ? [region] : [];
  });
}

export function recommendedRegion(
  country: string | undefined,
): PortalRegion | undefined {
  return eligibleRegions(country)[0];
}
