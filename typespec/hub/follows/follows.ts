import type { PaginationKey } from "../../common/pagination.ts";
import { isPaginationKey } from "../../common/pagination.ts";
import { isProfileAddress, type ProfileAddress } from "../profile/public.ts";
import type { HubHandle } from "../types.ts";

export const defaultLimit = 20;
export const maxLimit = 50;

export interface FollowUserRequest {
  user: ProfileAddress;
}

export function normalizeFollowUserRequest(
  request: FollowUserRequest,
): FollowUserRequest {
  return { ...request, user: request.user.trim() };
}

export function validateFollowUserRequest(
  request: FollowUserRequest,
): string[] {
  return isProfileAddress(request.user) ? [] : ["user"];
}

/** `pending` until the followed user's tenant answers. */
export const followStates = ["pending", "following"] as const;
export type FollowState = (typeof followStates)[number];

export function isFollowState(value: unknown): value is FollowState {
  return (followStates as readonly unknown[]).includes(value);
}

export interface FollowedUser {
  handle: HubHandle;
  state: FollowState;
  followed_at: string;
}

export interface ListFollowingRequest {
  pagination_key?: PaginationKey;
  limit?: number;
}

export function validateListFollowingRequest(
  request: ListFollowingRequest,
): string[] {
  const fields: string[] = [];
  if (
    request.pagination_key !== undefined &&
    !isPaginationKey(request.pagination_key)
  )
    fields.push("pagination_key");
  if (
    request.limit !== undefined &&
    (!Number.isInteger(request.limit) ||
      request.limit < 1 ||
      request.limit > maxLimit)
  )
    fields.push("limit");
  return fields;
}

export interface ListFollowingResponse {
  users: FollowedUser[];
  following_count: number;
  next_pagination_key?: PaginationKey;
}
