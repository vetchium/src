import {
  type InfiniteData,
  keepPreviousData,
  type QueryClient,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { getProblemType } from "@vetchium/portal-ui/api";
import { useRef, useState } from "react";
import type { PaginationKey } from "typespec/common/pagination";
import {
  normalizeBlockUserRequest,
  type RelationshipFollow,
  type RelationshipState,
} from "typespec/hub/blocks/blocks";
import { normalizeFollowUserRequest } from "typespec/hub/follows/follows";
import {
  minSearchQueryCodePoints,
  normalizeSearchUsersRequest,
  type SearchUsersResponse,
} from "typespec/hub/follows/search";
import { hubAPI } from "../../api/hub";
import { useIdempotencyKey } from "../../api/idempotency";
import { blocksQueryKey, relationshipQueryKey } from "../blocks/queries";
import { postsQueryKey } from "../posts/queries";
import { publicProfileQueryKey } from "../profile/queries";
import { followFailureEndsKey } from "./followKey";
import { pendingPollTracker } from "./pollInterval";

const pageSize = 20;

/**
 * The caller's relationship with one other user: follow, block, mute, and
 * whether the other user blocked the caller (PST-REL-009). A pending follow
 * is read again until the followed user's region answers.
 */
export function useRelationshipStateQuery(address: string, enabled: boolean) {
  const [pollInterval] = useState(pendingPollTracker);
  return useQuery({
    queryKey: [...relationshipQueryKey, "state", address],
    queryFn: () =>
      hubAPI.relationshipState(normalizeBlockUserRequest({ user: address })),
    retry: false,
    enabled,
    // The budget runs from the moment the follow became pending, not from
    // the count of reads, so a second follow polls again (PST-UI-011).
    refetchInterval: (query) =>
      pollInterval(
        query.state.data?.follow === "pending" ? address : null,
        Date.now(),
      ),
  });
}

/** The user searches the Following page keeps; a block, a mute, a follow, or
 * an unfollow refreshes them with the other relationship reads. */
export const userSearchQueryKey = [...relationshipQueryKey, "search"] as const;

/** Whether a search text is long enough to send (PST-SRC-001). */
export function isSearchable(query: string): boolean {
  return [...query.trim()].length >= minSearchQueryCodePoints;
}

/**
 * The users of one region that match `query`, prefix matches first, 20 a page
 * (PST-SRC-001). It sends nothing for a text under 2 characters and keeps the
 * previous results on screen while the next search loads. A result whose
 * follow is pending is read again on the schedule of PST-UI-011.
 */
export function useUserSearchQuery(region: string, query: string) {
  const [pollInterval] = useState(pendingPollTracker);
  const text = query.trim();
  return useInfiniteQuery({
    queryKey: [...userSearchQueryKey, region, text],
    queryFn: ({ pageParam }) =>
      hubAPI.searchUsers(
        normalizeSearchUsersRequest({
          region,
          query: text,
          limit: pageSize,
          ...(pageParam !== undefined && { pagination_key: pageParam }),
        }),
      ),
    initialPageParam: undefined as PaginationKey | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    enabled: isSearchable(text),
    placeholderData: keepPreviousData,
    retry: false,
    refetchInterval: (state) =>
      pollInterval(
        state.state.data?.pages
          .flatMap((page) => page.users)
          .find((user) => user.relationship.follow === "pending")?.handle ??
          null,
        Date.now(),
      ),
  });
}

/**
 * Shows a follow or an unfollow on every cached search result for `handle` at
 * once, before the searches read again. A follow also ends a mute.
 */
function patchSearchResults(
  queryClient: QueryClient,
  handle: string,
  patch: Partial<RelationshipState>,
) {
  queryClient.setQueriesData<InfiniteData<SearchUsersResponse>>(
    { queryKey: userSearchQueryKey },
    (data) =>
      data && {
        ...data,
        pages: data.pages.map((page) => ({
          ...page,
          users: page.users.map((user) =>
            user.handle === handle
              ? { ...user, relationship: { ...user.relationship, ...patch } }
              : user,
          ),
        })),
      },
  );
}

/** The caller's follows, newest first, and how many there are (PST-FOL-012). */
export function useFollowingQuery() {
  return useInfiniteQuery({
    queryKey: [...relationshipQueryKey, "list"],
    queryFn: ({ pageParam }) =>
      hubAPI.listFollowing({
        limit: pageSize,
        ...(pageParam !== undefined && { pagination_key: pageParam }),
      }),
    initialPageParam: undefined as PaginationKey | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    retry: false,
  });
}

/** How many users the caller follows, from a page of one. */
export function useFollowingCountQuery(enabled = true) {
  return useQuery({
    queryKey: [...relationshipQueryKey, "count"],
    queryFn: () => hubAPI.listFollowing({ limit: 1 }),
    select: (page) => page.following_count,
    retry: false,
    enabled,
  });
}

/** Refreshes every screen a follow, an unfollow, or a block changes. */
function useRelationshipInvalidation() {
  const queryClient = useQueryClient();
  return async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: relationshipQueryKey }),
      queryClient.invalidateQueries({ queryKey: blocksQueryKey }),
      queryClient.invalidateQueries({ queryKey: publicProfileQueryKey }),
      queryClient.invalidateQueries({ queryKey: postsQueryKey }),
    ]);
  };
}

/**
 * Follows a user. The same Idempotency-Key lasts until the follow succeeds or
 * ends in a definite failure, so a retry after a network error or a `202`
 * replays the first request. A `202` means
 * the followed user's region has not answered: the result is `pending` and the
 * relationship state shows "Follow pending" until it does. The key rotates
 * once the relationship is no longer `pending` after a `202`, because the
 * replay would answer the old operation instead of starting a new follow.
 */
export function useFollowMutation() {
  const invalidate = useRelationshipInvalidation();
  const queryClient = useQueryClient();
  const key = useIdempotencyKey();
  const lastUser = useRef<string | null>(null);
  const answeredPending = useRef(false);
  return useMutation({
    mutationFn: async ({
      address,
      current,
    }: {
      address: string;
      current: RelationshipFollow;
    }) => {
      if (
        (lastUser.current !== null && lastUser.current !== address) ||
        (answeredPending.current && current !== "pending")
      ) {
        key.rotate();
        answeredPending.current = false;
      }
      lastUser.current = address;
      let result: Awaited<ReturnType<typeof hubAPI.followUser>>;
      try {
        result = await hubAPI.followUser(
          normalizeFollowUserRequest({ user: address }),
          key.current(),
        );
      } catch (error) {
        // A stored refusal, the block, a limit, or a lost conflict answers the
        // same under the same key, so the next follow starts fresh. A network
        // error keeps the key and its retry replays the first request.
        if (followFailureEndsKey(getProblemType(error))) {
          key.rotate();
          lastUser.current = null;
          answeredPending.current = false;
        }
        throw error;
      }
      if (result === undefined) {
        key.rotate();
        lastUser.current = null;
        answeredPending.current = false;
        return "following" as const;
      }
      answeredPending.current = true;
      return "pending" as const;
    },
    onSuccess: (result, { address }) =>
      patchSearchResults(queryClient, address, {
        follow: result,
        muted: false,
      }),
    onSettled: invalidate,
  });
}

export function useUnfollowMutation() {
  const invalidate = useRelationshipInvalidation();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (address: string) =>
      hubAPI.unfollowUser(normalizeFollowUserRequest({ user: address })),
    onSuccess: (_, address) => {
      patchSearchResults(queryClient, address, { follow: "none" });
      return invalidate();
    },
  });
}
