import type { BrowserContext } from "@playwright/test";
import type { TestTenant } from "./admin-db.ts";

// One global Hub and Orgs portal serve every region; each region's API lives
// on its own host. See agent-guides/ui.md.
export const HUB_PORTAL = "http://vetchium.localhost";
export const ORGS_PORTAL = "http://orgs.vetchium.localhost";

export function apiOrigin(tenant: TestTenant): string {
  return `http://${tenant}.api.vetchium.localhost`;
}

// Regional preferences used by signup and password recovery.
const regionKeys = {
  hub: "vetchium.hub.region",
  orgs: "vetchium.orgs.region",
} as const;

/**
 * Starts every page in `context` with `tenant` remembered as the portal's
 * preference. Sign-in ignores it: Orgs requires a choice on the page, and Hub
 * looks the account up.
 */
export async function rememberRegion(
  context: BrowserContext,
  portal: keyof typeof regionKeys,
  tenant: TestTenant,
): Promise<void> {
  await context.addInitScript(
    ([key, value]) => {
      if (globalThis.localStorage.getItem(key) === null) {
        globalThis.localStorage.setItem(key, value);
      }
    },
    [regionKeys[portal], tenant] as const,
  );
}

const locations = {
  deu: "germany",
  ind1: "india",
  sgp: "singapore",
  usa1: "us-east",
} as const;

// A data country that each tenant holds, for a link that a test builds.
const heldCountries = { deu: "DE", ind1: "IN", sgp: "SG", usa1: "US" } as const;

/** The `country` and `location` that a link for an account names. */
export function linkPlace(
  tenant: TestTenant,
  country: string = heldCountries[tenant],
): string {
  return `country=${country}&location=${locations[tenant]}`;
}

/**
 * Reads the token, and checks the location, of an emailed portal link such as
 * `<portal>/reset-password?country=SG&location=singapore&token=...`.
 */
export function emailedLinkToken(
  body: string,
  path: string,
  tenant: TestTenant,
): string | undefined {
  const match = body.match(
    new RegExp(
      `${path}\\?country=[A-Z]{2}&location=${locations[tenant]}&token=([0-9a-f]{64})`,
    ),
  );
  return match?.[1];
}
