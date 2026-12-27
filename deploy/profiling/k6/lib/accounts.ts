import { SharedArray } from "k6/data";

// The seeder writes this file for every account of the sizing
// (PRF-SEED-007); load.sh mounts it at /state.
const accountsPath = "/state/accounts.json";

export interface HubUser {
  handle: string;
  token: string;
}

export interface OrgUser {
  email: string;
  token: string;
}

export interface OrgAccount {
  // Pending invitation tokens of a tenant's first Org; absent elsewhere.
  invitations?: string[];
  domain: string;
  users: OrgUser[];
}

interface RegionAccounts {
  baseURL: string;
  hubUsers: HubUser[];
  orgs: OrgAccount[];
}

interface AccountsFile {
  password: string;
  regions: Record<string, RegionAccounts>;
}

// Each SharedArray builds once, in the first VU, and every VU reads the same
// memory, so a file of hundreds of thousands of Hub users costs one copy. The
// arrays share one parse, which only the first VU's initialization runs and
// which the garbage collector frees afterwards. A SharedArray element is
// deserialized on each read, so the users and Orgs of a region are one array
// each, not one element per account.
let parsed: AccountsFile | undefined;
function load(): AccountsFile {
  parsed ??= JSON.parse(open(accountsPath)) as AccountsFile;
  return parsed;
}

const regionList = new SharedArray("regions", () =>
  Object.keys(load().regions).sort(),
);
const baseURLList = new SharedArray("base-urls", () => {
  const file = load();
  return Object.keys(file.regions)
    .sort()
    .map((region) => file.regions[region]?.baseURL ?? "");
});

export const regions: readonly string[] = Array.from(regionList);

const hubUsersByRegion = new Map<string, readonly HubUser[]>();
const orgsByRegion = new Map<string, readonly OrgAccount[]>();
for (const region of regions) {
  hubUsersByRegion.set(
    region,
    new SharedArray(`hub-users-${region}`, () => {
      return load().regions[region]?.hubUsers ?? [];
    }),
  );
  orgsByRegion.set(
    region,
    new SharedArray(`orgs-${region}`, () => {
      return load().regions[region]?.orgs ?? [];
    }),
  );
}

function known<T>(byRegion: Map<string, T>, region: string): T {
  const found = byRegion.get(region);
  if (found === undefined) {
    throw new Error(`no region ${region} in ${accountsPath}`);
  }
  return found;
}

export function baseURL(region: string): string {
  const index = regions.indexOf(region);
  if (index < 0) throw new Error(`no region ${region} in ${accountsPath}`);
  return baseURLList[index] ?? "";
}

export function hubUsers(region: string): readonly HubUser[] {
  return known(hubUsersByRegion, region);
}

export function orgs(region: string): readonly OrgAccount[] {
  return known(orgsByRegion, region);
}

// A VU walks the accounts from a start that differs per VU, so concurrent VUs
// act as different users, and each iteration moves on to the next one.
function spread(count: number, offset: number): number {
  if (count === 0) throw new Error("no accounts to pick from");
  return ((((__VU - 1) * 7919 + __ITER + offset) % count) + count) % count;
}

export function pickHubUser(region: string, offset = 0): HubUser {
  const users = hubUsers(region);
  return users[spread(users.length, offset)] as HubUser;
}

export function pickOrg(region: string, offset = 0): OrgAccount {
  const list = orgs(region);
  return list[spread(list.length, offset)] as OrgAccount;
}

export function pickOrgUser(org: OrgAccount, offset = 0): OrgUser {
  return org.users[spread(org.users.length, offset)] as OrgUser;
}

// Chooses a region by weight, for example 70/30 to send 30% across regions.
export function pickRegion(home: string, crossShare: number): string {
  if (regions.length < 2 || Math.random() >= crossShare) return home;
  const others = regions.filter((region) => region !== home);
  return others[Math.floor(Math.random() * others.length)] as string;
}

const passwords = new SharedArray("password", () => [load().password]);

/** What every seeded user signs in with. */
export function password(): string {
  return passwords[0] ?? "";
}

/** The address a seeded Hub user signs in with, by position in its region. */
export function hubEmail(region: string, index: number): string {
  return `user${index + 1}@${region}.profiling.test`;
}
