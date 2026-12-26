import { countryCodeValues, isCountryCode } from "typespec/common/countries";
import type { CountryCode } from "typespec/common/localization";
import { type PortalEnvironment, servesHTTPS } from "./portal-environment.ts";

export {
  type PortalEnvironment,
  parsePortalEnvironment,
  portalEnvironments,
} from "./portal-environment.ts";

export interface PortalRegion {
  readonly tenantId: string;
  readonly location: string;
  readonly hostingCountry: CountryCode;
  readonly apiOrigin: string;
  readonly hubSignupEnabled: boolean;
  readonly orgSignupEnabled: boolean;
}

/** The tenants that hold a data country, the preferred one first. */
export interface CountryTenants {
  readonly country: CountryCode;
  readonly tenants: readonly string[];
}

export interface RegionTable {
  readonly defaultTenant: string;
  readonly tenants: readonly PortalRegion[];
  readonly countries: readonly CountryTenants[];
}

export function countryTenants(
  table: RegionTable,
  country: string | undefined,
): readonly string[] {
  return (
    table.countries.find((entry) => entry.country === country)?.tenants ?? []
  );
}

// Mirrors the backend's tenant id rule so the UI cannot hold a region the
// backend would refuse to name.
const tenantIdPattern = /^[a-z][a-z0-9-]{0,62}$/;
const locationPattern = /^[a-z][a-z0-9]*(-[a-z0-9]+)*$/;

const tenantMembers = [
  "tenantId",
  "location",
  "hostingCountry",
  "apiOrigin",
  "hubSignupEnabled",
  "orgSignupEnabled",
];
const tableMembers = ["defaultTenant", "tenants", "countries"];

export function parseRegionTable(
  raw: unknown,
  environment: PortalEnvironment,
): RegionTable {
  const table = record(raw, "regionTable", tableMembers);
  if (!Array.isArray(table.tenants) || table.tenants.length === 0) {
    throw new Error("tenants must be a non-empty array");
  }
  const ids = new Set<string>();
  const locations = new Set<string>();
  const origins = new Set<string>();
  const tenants = table.tenants.map((value: unknown, index: number) => {
    const at = `tenants[${index}]`;
    const tenant = record(value, at, tenantMembers);
    const { tenantId, location, hostingCountry, apiOrigin } = tenant;
    if (
      typeof tenantId !== "string" ||
      !tenantIdPattern.test(tenantId) ||
      ids.has(tenantId)
    ) {
      throw new Error(`${at}.tenantId must be a unique tenant id`);
    }
    ids.add(tenantId);
    if (
      typeof location !== "string" ||
      !locationPattern.test(location) ||
      locations.has(location)
    ) {
      throw new Error(`${at}.location must be a unique lowercase slug`);
    }
    locations.add(location);
    if (!isCountryCode(hostingCountry)) {
      throw new Error(`${at}.hostingCountry must be a country code`);
    }
    if (
      typeof apiOrigin !== "string" ||
      !isOrigin(apiOrigin, servesHTTPS(environment)) ||
      origins.has(apiOrigin)
    ) {
      throw new Error(
        `${at}.apiOrigin must be a unique origin, HTTPS in staging and production`,
      );
    }
    origins.add(apiOrigin);
    return {
      tenantId,
      location,
      hostingCountry,
      apiOrigin,
      hubSignupEnabled: boolean(
        tenant.hubSignupEnabled,
        `${at}.hubSignupEnabled`,
      ),
      orgSignupEnabled: boolean(
        tenant.orgSignupEnabled,
        `${at}.orgSignupEnabled`,
      ),
    };
  });

  if (
    typeof table.defaultTenant !== "string" ||
    !ids.has(table.defaultTenant)
  ) {
    throw new Error("defaultTenant must name a tenant in the table");
  }
  return {
    defaultTenant: table.defaultTenant,
    tenants,
    countries: countries(table.countries, ids),
  };
}

function countries(value: unknown, ids: Set<string>): CountryTenants[] {
  if (!Array.isArray(value)) throw new Error("countries must be an array");
  const listed = new Set<CountryCode>();
  const entries = value.map((item: unknown, index: number) => {
    const at = `countries[${index}]`;
    const { country, tenants } = record(item, at, ["country", "tenants"]);
    if (!isCountryCode(country) || listed.has(country)) {
      throw new Error(`${at}.country must be a unique country code`);
    }
    listed.add(country);
    if (
      !Array.isArray(tenants) ||
      tenants.length === 0 ||
      !tenants.every((id) => typeof id === "string" && ids.has(id)) ||
      new Set(tenants).size !== tenants.length
    ) {
      throw new Error(`${at}.tenants must be unique tenants of the table`);
    }
    return { country, tenants: [...(tenants as string[])] };
  });
  const missing = countryCodeValues.find((code) => !listed.has(code));
  if (missing !== undefined) {
    throw new Error(`countries lacks ${missing}`);
  }
  return entries;
}

function record(
  value: unknown,
  at: string,
  members?: readonly string[],
): Record<string, unknown> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    throw new Error(`${at} must be an object`);
  }
  const unknown = members
    ? Object.keys(value).find((key) => !members.includes(key))
    : undefined;
  if (unknown !== undefined) {
    throw new Error(`${at}.${unknown} is not a known member`);
  }
  return value as Record<string, unknown>;
}

function boolean(value: unknown, at: string): boolean {
  if (typeof value !== "boolean") throw new Error(`${at} must be a boolean`);
  return value;
}

function isOrigin(value: string, requireHTTPS: boolean): boolean {
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return false;
  }
  if (url.origin !== value) return false;
  return (
    url.protocol === "https:" || (!requireHTTPS && url.protocol === "http:")
  );
}
