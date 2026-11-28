import {
  useInfiniteQuery,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import type { PaginationKey } from "typespec/common/pagination";
import {
  type BlockUserRequest,
  normalizeBlockUserRequest,
} from "typespec/hub/blocks/blocks";
import { hubAPI } from "../../api/hub";
import { postsQueryKey } from "../posts/queries";
import { publicProfileQueryKey } from "../profile/queries";

export const blocksQueryKey = ["hub", "blocks"] as const;

/** The relationship states and follow lists a block, a mute, or a follow changes. */
export const relationshipQueryKey = ["hub", "relationships"] as const;

const pageSize = 20;

export function useBlockedUsersQuery() {
  return useInfiniteQuery({
    queryKey: [...blocksQueryKey, "blocked"],
    queryFn: ({ pageParam }) =>
      hubAPI.listBlockedUsers({
        limit: pageSize,
        ...(pageParam !== undefined && { pagination_key: pageParam }),
      }),
    initialPageParam: undefined as PaginationKey | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    retry: false,
  });
}

export function useMutedUsersQuery() {
  return useInfiniteQuery({
    queryKey: [...blocksQueryKey, "muted"],
    queryFn: ({ pageParam }) =>
      hubAPI.listMutedUsers({
        limit: pageSize,
        ...(pageParam !== undefined && { pagination_key: pageParam }),
      }),
    initialPageParam: undefined as PaginationKey | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    retry: false,
  });
}

type BlockAction = "block" | "unblock" | "mute" | "unmute";

const actions: Record<BlockAction, (body: BlockUserRequest) => Promise<void>> =
  {
    block: hubAPI.blockUser,
    unblock: hubAPI.unblockUser,
    mute: hubAPI.muteUser,
    unmute: hubAPI.unmuteUser,
  };

/** Runs one block or mute change, then refreshes every list and state a block
 * or a mute ends a follow in. */
export function useBlockActionMutation(action: BlockAction) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (address: string) =>
      actions[action](normalizeBlockUserRequest({ user: address })),
    onSuccess: () =>
      Promise.all(
        [
          blocksQueryKey,
          relationshipQueryKey,
          publicProfileQueryKey,
          postsQueryKey,
        ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
      ),
  });
}
