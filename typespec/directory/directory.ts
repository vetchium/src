import type { CountryCode } from "../common/localization.ts";
import { type HubHandle, type HubUserDID, isHubHandle } from "../hub/types.ts";
import type { OrgDID, OrgDomain } from "../orgs/types.ts";

export type HubAlias = string;
export type TenantID = string;
export type CommandID = string;
export type ProfileSlugKind = "handle" | "alias";
export type PrincipalState = "provisioning" | "active";
export type EmailDigest = string;
export type DigestKeyID = string;
export type EmailChangeReservationState =
  | "reserved"
  | "cancelled"
  | "finalized";

const reservedAliases = new Set([
  "api",
  "admin",
  "auth",
  "help",
  "jobs",
  "login",
  "logout",
  "media",
  "org",
  "privacy",
  "settings",
  "signup",
  "support",
  "terms",
  "u",
]);
export function isHubAlias(value: unknown): value is HubAlias {
  return (
    typeof value === "string" &&
    value.length >= 3 &&
    value.length <= 30 &&
    /^[a-z][a-z0-9]*(-[a-z0-9]+)*$/.test(value) &&
    !reservedAliases.has(value) &&
    !isHubHandle(value)
  );
}
export function isTenantID(value: unknown): value is TenantID {
  return typeof value === "string" && /^[a-z][a-z0-9]{2,15}$/.test(value);
}
export function isCommandID(value: unknown): value is CommandID {
  return (
    typeof value === "string" &&
    /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(
      value,
    )
  );
}
export function isProfileSlug(value: unknown): value is string {
  return typeof value === "string" && (isHubHandle(value) || isHubAlias(value));
}
export function isEmailDigest(value: unknown): value is EmailDigest {
  return typeof value === "string" && /^[0-9a-f]{64}$/.test(value);
}
export function isDigestKeyID(value: unknown): value is DigestKeyID {
  return typeof value === "string" && /^[0-9a-f]{16}$/.test(value);
}

export interface ResolveProfileSlugRequest {
  slug: string;
}
export function validateResolveProfileSlugRequest(
  request: ResolveProfileSlugRequest,
): string[] {
  return isProfileSlug(request.slug) ? [] : ["slug"];
}
export interface ResolveProfileSlugResponse {
  hub_user_did: HubUserDID;
  slug: string;
  kind: ProfileSlugKind;
  country_shard_id: CountryShardID;
  country_shard_version: number;
}
export interface ReserveHubPrincipalRequest {
  command_id: CommandID;
  hub_user_did: HubUserDID;
  handle: HubHandle;
  country_shard_id: CountryShardID;
  provisioning_expires_at: string;
  account_email_digest: EmailDigest;
  digest_key_id: DigestKeyID;
}
export interface ActivateHubPrincipalRequest {
  command_id: CommandID;
  hub_user_did: HubUserDID;
}
export interface SetHubAliasRequest {
  command_id: CommandID;
  hub_user_did: HubUserDID;
  profile_alias: HubAlias | null;
  downgrade_release_if_alias?: HubAlias;
}
export interface PrincipalCommandResponse {
  hub_user_did: HubUserDID;
  handle: HubHandle;
  profile_alias: HubAlias | null;
  country_shard_id: CountryShardID;
  country_shard_version: number;
  state: PrincipalState;
}
export interface ResolveOrgDomainRequest {
  domain: OrgDomain;
}
export interface ResolveOrgDomainResponse {
  org_did: OrgDID;
  domain: OrgDomain;
  country_shard_id: CountryShardID;
  country_shard_version: number;
}
export interface ReserveOrgPrincipalRequest {
  command_id: CommandID;
  org_did: OrgDID;
  domain: OrgDomain;
  country_shard_id: CountryShardID;
  provisioning_expires_at: string;
}
export interface ActivateOrgPrincipalRequest {
  command_id: CommandID;
  org_did: OrgDID;
}
export interface ReleaseOrgDomainRequest {
  command_id: CommandID;
  org_did: OrgDID;
  domain: OrgDomain;
}
export interface ClaimOrgDomainRequest {
  command_id: CommandID;
  org_did: OrgDID;
  domain: OrgDomain;
}
export interface OrgPrincipalCommandResponse {
  org_did: OrgDID;
  domain: OrgDomain | null;
  country_shard_id: CountryShardID;
  country_shard_version: number;
  state: PrincipalState;
}

export const PrincipalHubUser = "hub_user" as const;
export const PrincipalOrg = "org" as const;
export type PrincipalType = typeof PrincipalHubUser | typeof PrincipalOrg;
export type PrincipalDID = string;
export function isPrincipalType(value: unknown): value is PrincipalType {
  return value === PrincipalHubUser || value === PrincipalOrg;
}
/** Hub user and Org DIDs are both UUIDv7. */
export function isPrincipalDID(value: unknown): value is PrincipalDID {
  return (
    typeof value === "string" &&
    /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(
      value,
    )
  );
}
export interface ResolvePrincipalRequest {
  principal_type: PrincipalType;
  principal_did: PrincipalDID;
}
export function validateResolvePrincipalRequest(
  request: ResolvePrincipalRequest,
): string[] {
  if (!isPrincipalType(request.principal_type)) return ["principal_type"];
  return isPrincipalDID(request.principal_did) ? [] : ["principal_did"];
}
export interface ResolvePrincipalResponse {
  principal_type: PrincipalType;
  principal_did: PrincipalDID;
  country_shard_id: CountryShardID;
  country_shard_version: number;
}
export interface ResolveHubAccountEmailRequest {
  email_digest: EmailDigest;
  digest_key_id: DigestKeyID;
}
export interface ResolveHubAccountEmailResponse {
  country_shard_id: CountryShardID;
  country_shard_version: number;
}
export interface ReserveHubAccountEmailChangeRequest {
  command_id: CommandID;
  change_id: CommandID;
  hub_user_did: HubUserDID;
  new_email_digest: EmailDigest;
  not_after: string;
  digest_key_id: DigestKeyID;
}
export interface FinalizeHubAccountEmailChangeRequest {
  command_id: CommandID;
  change_id: CommandID;
  hub_user_did: HubUserDID;
}
export interface AbandonHubAccountEmailChangeRequest {
  command_id: CommandID;
  change_id: CommandID;
  hub_user_did: HubUserDID;
  not_after: string;
}
export interface HubAccountEmailChangeReservationResponse {
  state: EmailChangeReservationState;
}

/** The permanent number of all accounts of one data country in one tenant. */
export type CountryShardID = number;
export const FirstCountryShardID = 101;
export function isCountryShardID(value: unknown): value is CountryShardID {
  return Number.isInteger(value) && (value as number) >= FirstCountryShardID;
}
export interface CountryShard {
  country_shard_id: CountryShardID;
  data_country: CountryCode;
  tenant_id: TenantID;
  version: number;
}
export type ListCountryShardsRequest = Record<string, never>;
export interface ListCountryShardsResponse {
  country_shards: CountryShard[];
}
