import type { PaginationKey } from "../../common/pagination.ts";
import { isPaginationKey } from "../../common/pagination.ts";
import type { HubAlias, TenantID } from "../../directory/directory.ts";
import { isTenantID } from "../../directory/directory.ts";
import type { RelationshipState } from "../blocks/blocks.ts";
import type { HubHandle, HubUserDID } from "../types.ts";
import { isHubHandle, isHubUserDID } from "../types.ts";
import { maxLimit } from "./follows.ts";

export const minSearchQueryCodePoints = 2;
export const maxSearchQueryCodePoints = 64;
const maxSearchSortName = 400;

function validSearchQuery(query: string): boolean {
  const size = [...query].length;
  return (
    size >= minSearchQueryCodePoints &&
    size <= maxSearchQueryCodePoints &&
    !query.includes("\0")
  );
}

/** Finds Hub users in one region (PST-SRC-001). */
export interface SearchUsersRequest {
  region: TenantID;
  /** 2 to 64 code points after trimming. */
  query: string;
  limit?: number;
  /**
   * Opaque; it encodes a position, so no other user's DID reaches the
   * browser.
   */
  pagination_key?: PaginationKey;
}

export function normalizeSearchUsersRequest(
  request: SearchUsersRequest,
): SearchUsersRequest {
  return { ...request, query: request.query.trim() };
}

export function validateSearchUsersRequest(
  request: SearchUsersRequest,
): string[] {
  const fields: string[] = [];
  if (!isTenantID(request.region)) fields.push("region");
  if (typeof request.query !== "string" || !validSearchQuery(request.query))
    fields.push("query");
  if (
    request.limit !== undefined &&
    (!Number.isInteger(request.limit) ||
      request.limit < 1 ||
      request.limit > maxLimit)
  )
    fields.push("limit");
  if (
    request.pagination_key !== undefined &&
    !isPaginationKey(request.pagination_key)
  )
    fields.push("pagination_key");
  return fields;
}

/** One match. It carries no DID. */
export interface SearchedUser {
  handle: HubHandle;
  alias?: HubAlias;
  display_name: string;
  picture_url?: string;
  relationship: RelationshipState;
}

export interface SearchUsersResponse {
  users: SearchedUser[];
  next_pagination_key?: PaginationKey;
}

/**
 * Where the next page resumes: after this prefix rank (0 when a display name,
 * handle, or active alias starts with the query, else 1), lowercased display
 * name, then handle.
 */
export interface UserSearchPosition {
  prefix_rank: number;
  sort_name: string;
  handle: HubHandle;
}

function validatePosition(position: UserSearchPosition, prefix: string) {
  const fields: string[] = [];
  if (position.prefix_rank !== 0 && position.prefix_rank !== 1)
    fields.push(`${prefix}prefix_rank`);
  const size = [...position.sort_name].length;
  if (size < 1 || size > maxSearchSortName || position.sort_name.includes("\0"))
    fields.push(`${prefix}sort_name`);
  if (!isHubHandle(position.handle)) fields.push(`${prefix}handle`);
  return fields;
}

export interface PeerSearchUsersRequest {
  viewer_hub_user_did: HubUserDID;
  viewer_handle: HubHandle;
  query: string;
  limit: number;
  after?: UserSearchPosition;
}

export function normalizePeerSearchUsersRequest(
  request: PeerSearchUsersRequest,
): PeerSearchUsersRequest {
  return { ...request, query: request.query.trim() };
}

export function validatePeerSearchUsersRequest(
  request: PeerSearchUsersRequest,
): string[] {
  const fields: string[] = [];
  if (!isHubUserDID(request.viewer_hub_user_did))
    fields.push("viewer_hub_user_did");
  if (!isHubHandle(request.viewer_handle)) fields.push("viewer_handle");
  if (!validSearchQuery(request.query)) fields.push("query");
  if (
    !Number.isInteger(request.limit) ||
    request.limit < 1 ||
    request.limit > maxLimit
  )
    fields.push("limit");
  if (request.after !== undefined)
    fields.push(...validatePosition(request.after, "after."));
  return fields;
}

/** Carries the DID so hub-api can join relationship rows. */
export interface PeerSearchedUser {
  hub_user_did: HubUserDID;
  handle: HubHandle;
  alias?: HubAlias;
  display_name: string;
  picture_url?: string;
  position: UserSearchPosition;
}

export interface PeerSearchUsersResponse {
  users: PeerSearchedUser[];
  /** Whether the tenant holds more matches after the last one returned. */
  has_more: boolean;
}

export interface RelaySearchUsersRequest {
  tenant: TenantID;
  search: PeerSearchUsersRequest;
}

export function normalizeRelaySearchUsersRequest(
  request: RelaySearchUsersRequest,
): RelaySearchUsersRequest {
  return {
    tenant: request.tenant,
    search: normalizePeerSearchUsersRequest(request.search),
  };
}

export function validateRelaySearchUsersRequest(
  request: RelaySearchUsersRequest,
): string[] {
  const fields: string[] = [];
  if (!isTenantID(request.tenant)) fields.push("tenant");
  for (const field of validatePeerSearchUsersRequest(request.search))
    fields.push(`search.${field}`);
  return fields;
}
