import {
  countryTenants,
  type PortalRegion,
  type RegionTable,
} from "./regions.ts";
import { createRememberedSessionStorage } from "./session.ts";

export function findRegion(
  table: RegionTable,
  tenantId: unknown,
): PortalRegion | undefined {
  return table.tenants.find((region) => region.tenantId === tenantId);
}

/**
 * Reads the `region` parameter an emailed link carries. The link is
 * attacker-controllable, so only a region in the compiled-in table is
 * accepted; anything else is `null`, which the caller presents as an invalid
 * link rather than guessing a region.
 */
export function regionFromSearchParams(
  table: RegionTable,
  params: URLSearchParams,
): string | null {
  const values = params.getAll("region");
  if (values.length !== 1) return null;
  return findRegion(table, values[0])?.tenantId ?? null;
}

/**
 * Reads the `country` and `location` an emailed link carries and answers the
 * region that holds that country's accounts at that location. The link is
 * attacker-controllable, so only a pair in the compiled-in table is accepted;
 * anything else is `null`, which the caller presents as an invalid link.
 */
export function regionFromEmailLink(
  table: RegionTable,
  params: URLSearchParams,
): string | null {
  const countries = params.getAll("country");
  const locations = params.getAll("location");
  if (countries.length !== 1 || locations.length !== 1) return null;
  const region = table.tenants.find(
    (tenant) => tenant.location === locations[0],
  );
  if (region === undefined) return null;
  return countryTenants(table, countries[0]).includes(region.tenantId)
    ? region.tenantId
    : null;
}

/**
 * The API origin for requests made with the stored session: the region that
 * issued its token. A request without a session must name its region
 * explicitly, so neither the picker nor a link can redirect a token, and a
 * request with no region at all fails instead of guessing one.
 */
export function createSessionAPIOrigin({
  table,
  sessionTenant,
}: {
  table: RegionTable;
  sessionTenant: () => string | null;
}): () => string {
  return () => {
    const tenantId = sessionTenant();
    const region = findRegion(table, tenantId);
    if (region === undefined) {
      throw new Error(
        tenantId === null
          ? "a request without a session must name its region"
          : `unknown region ${JSON.stringify(tenantId)}`,
      );
    }
    return region.apiOrigin;
  };
}

export interface RegionalSession<Session> {
  tenantId: string;
  session: Session;
}

/**
 * Stores a session together with the region that issued it. A stored session
 * naming no region, or one missing from the compiled-in table, reads as no
 * session: its token is only meaningful to the region that issued it.
 */
export function createRegionalSessionStorage<Session>({
  key,
  table,
  parse,
}: {
  key: string;
  table: RegionTable;
  parse: (value: unknown) => Session | null;
}) {
  return createRememberedSessionStorage<RegionalSession<Session>>({
    key,
    parse: (value) => {
      if (!value) return null;
      try {
        const stored: unknown = JSON.parse(value);
        if (typeof stored !== "object" || stored === null) return null;
        const { tenantId, session } = stored as Record<string, unknown>;
        const region = findRegion(table, tenantId);
        const parsed = parse(session);
        if (region === undefined || parsed === null) return null;
        return { tenantId: region.tenantId, session: parsed };
      } catch {
        return null;
      }
    },
  });
}
