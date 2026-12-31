import type { CountryCode } from "typespec/common/localization";
import { APIError } from "./api.ts";
import { findRegion } from "./region-selection.ts";
import {
  countryTenants,
  type PortalRegion,
  type RegionTable,
} from "./regions.ts";

/** Finds, at `tenantId`, the tenant that a signed-out request goes to. */
export type AccountLookup = (
  tenantId: string,
  signal: AbortSignal,
) => Promise<{ tenant_id: string }>;

/** The data country, and the location when the country has several tenants,
 * that a person gives when no tenant can look their account up. */
export interface HomeCountryChoice {
  data_country?: CountryCode;
  location?: string;
}

export class AccountDirectoryUnavailableError extends Error {
  constructor() {
    super("no tenant can look accounts up");
    this.name = "AccountDirectoryUnavailableError";
  }
}

const lookupTimeoutMilliseconds = 8000;

/** `defaultTenant` first, then the tenants after it in table order. */
function lookupOrder(table: RegionTable): readonly PortalRegion[] {
  const first = table.tenants.findIndex(
    (region) => region.tenantId === table.defaultTenant,
  );
  return [...table.tenants.slice(first), ...table.tenants.slice(0, first)];
}

/**
 * The home tenant of an account (CS-LOG-002). The next tenant is asked only
 * when one does not answer or fails; a refusal such as 429 is thrown, because
 * asking elsewhere would get around it. The answer must be in the compiled-in
 * table, so that no response can send a password anywhere else.
 */
export async function findAccountTenant(
  table: RegionTable,
  lookup: AccountLookup,
  timeoutMilliseconds = lookupTimeoutMilliseconds,
): Promise<string> {
  for (const region of lookupOrder(table)) {
    let answer: Awaited<ReturnType<AccountLookup>>;
    try {
      answer = await lookup(
        region.tenantId,
        AbortSignal.timeout(timeoutMilliseconds),
      );
    } catch (error) {
      if (error instanceof APIError && error.status < 500) throw error;
      continue;
    }
    const home = findRegion(table, answer.tenant_id);
    if (home === undefined) {
      throw new Error(`unknown region ${JSON.stringify(answer.tenant_id)}`);
    }
    return home.tenantId;
  }
  throw new AccountDirectoryUnavailableError();
}

/** The tenant that a person's choice names, when the choice is complete. */
export function chosenTenant(
  table: RegionTable,
  { data_country, location }: HomeCountryChoice,
): string | undefined {
  const tenants = countryTenants(table, data_country);
  if (tenants.length === 1) return tenants[0];
  return tenants.find(
    (tenantId) => findRegion(table, tenantId)?.location === location,
  );
}

/**
 * The tenant for one submit: always looked up first, and the person's choice
 * only when no tenant can look accounts up (CS-LOG-006).
 */
export async function homeTenant(
  table: RegionTable,
  lookup: AccountLookup,
  choice: HomeCountryChoice,
  onDirectory: (down: boolean) => void,
): Promise<string> {
  try {
    const tenantId = await findAccountTenant(table, lookup);
    onDirectory(false);
    return tenantId;
  } catch (error) {
    if (!(error instanceof AccountDirectoryUnavailableError)) throw error;
    onDirectory(true);
    const chosen = chosenTenant(table, choice);
    if (chosen === undefined) throw error;
    return chosen;
  }
}
