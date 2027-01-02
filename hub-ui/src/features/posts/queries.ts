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
import { useRef } from "react";
import type { IdempotencyKey } from "typespec/common/idempotency";
import type { PaginationKey } from "typespec/common/pagination";
import type { PendingOperation } from "typespec/hub/operations/operations";
import {
  type CreatePostRequest,
  type EditPostRequest,
  type ListPostKind,
  normalizeCreatePostRequest,
  normalizeEditPostRequest,
  type Post,
  type SetPostRepliesRequest,
} from "typespec/hub/posts/posts";
import {
  type CreateQuoteRequest,
  normalizeCreateQuoteRequest,
} from "typespec/hub/posts/quotes";
import {
  normalizeRepeatPostRequest,
  type RepeatPostRequest,
} from "typespec/hub/posts/repeats";
import {
  type EditReplyRequest,
  type HideReplyRequest,
  type ListRepliesResponse,
  normalizeEditReplyRequest,
  normalizeLocateReplyRequest,
  normalizeReplyRequest,
  type Reply,
  type ReplyRequest,
} from "typespec/hub/posts/replies";
import { maxCardHandles, type ProfileCard } from "typespec/hub/profile/cards";
import { HubReplyNotFoundError } from "typespec/problem/hub/posts";
import { isProblem } from "../../api/client";
import { hubAPI } from "../../api/hub";
import { useIdempotencyKey } from "../../api/idempotency";
import { usePendingOperations } from "../../app/PendingOperationContext";
import { OperationStillPendingError, settle } from "../applications/actions";

export const postsQueryKey = ["hub", "posts"] as const;

const pageSize = 20;

/** The live posts of one profile, newest first (PST-POS-011). */
export function usePostsQuery(
  owner: string,
  enabled: boolean,
  /** Only the owner's published Articles, with no Repeats (ART-RD-006). */
  kind?: ListPostKind,
) {
  return useInfiniteQuery({
    queryKey: [...postsQueryKey, "list", owner, kind ?? "all"],
    queryFn: ({ pageParam }) =>
      hubAPI.listPosts({
        owner,
        limit: pageSize,
        ...(kind !== undefined && { kind }),
        ...(pageParam !== undefined && { pagination_key: pageParam }),
      }),
    initialPageParam: undefined as PaginationKey | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    retry: false,
    enabled,
  });
}

/**
 * The caller's Timeline: own posts and quotes and those of followed users,
 * newest first (PST-TL-001). A page can be short, so only a missing key ends
 * the list (PST-TL-006). It sits under `postsQueryKey`, so a post, a quote, a
 * follow, a block, and a mute refresh it.
 */
export function useTimelineQuery() {
  return useInfiniteQuery({
    queryKey: [...postsQueryKey, "timeline"],
    queryFn: ({ pageParam }) =>
      hubAPI.listTimeline({
        limit: pageSize,
        ...(pageParam !== undefined && { pagination_key: pageParam }),
      }),
    initialPageParam: undefined as PaginationKey | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    retry: false,
  });
}

export function usePostQuery(owner: string, postID: string, enabled: boolean) {
  return useQuery({
    queryKey: [...postsQueryKey, "get", owner, postID],
    queryFn: () => hubAPI.getPost({ owner, post_id: postID }),
    retry: false,
    enabled,
  });
}

function usePostsInvalidation() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: postsQueryKey });
}

/**
 * For a write the target's owner counts later (PST-RPT-007, PST-QTE-012): the
 * reload right after it can still hold the old count, so it is left out of
 * date and the next screen reads again.
 */
function useUncountedInvalidation() {
  const queryClient = useQueryClient();
  return async () => {
    await queryClient.invalidateQueries({ queryKey: postsQueryKey });
    await queryClient.invalidateQueries({
      queryKey: postsQueryKey,
      refetchType: "none",
    });
  };
}

/**
 * Holds one Idempotency-Key for one draft. A retry of the same request sends
 * the same key, so a lost answer does not post twice. A changed request or a
 * success takes a new key.
 */
function useDraftKey() {
  const key = useIdempotencyKey();
  const lastRequest = useRef<string | null>(null);
  return {
    keyFor(request: unknown): IdempotencyKey {
      const serialized = JSON.stringify(request);
      if (lastRequest.current !== null && lastRequest.current !== serialized) {
        key.rotate();
      }
      lastRequest.current = serialized;
      return key.current();
    },
    done(): void {
      key.rotate();
      lastRequest.current = null;
    },
  };
}

export function useCreatePostMutation() {
  const invalidate = usePostsInvalidation();
  const draft = useDraftKey();
  return useMutation({
    mutationFn: (request: CreatePostRequest) => {
      const normalized = normalizeCreatePostRequest(request);
      return hubAPI.createPost(normalized, draft.keyFor(normalized));
    },
    onSuccess: () => {
      draft.done();
      return invalidate();
    },
  });
}

export function useEditPostMutation() {
  const invalidate = usePostsInvalidation();
  return useMutation({
    mutationFn: (request: EditPostRequest) =>
      hubAPI.editPost(normalizeEditPostRequest(request)),
    onSuccess: invalidate,
  });
}

export function useSetPostRepliesMutation() {
  const invalidate = usePostsInvalidation();
  return useMutation({
    mutationFn: (request: SetPostRepliesRequest) =>
      hubAPI.setPostReplies(request),
    onSuccess: invalidate,
  });
}

export function useRemovePostMutation() {
  const invalidate = usePostsInvalidation();
  return useMutation({
    mutationFn: (post: Post) => hubAPI.removePost({ post_id: post.post_id }),
    onSuccess: invalidate,
  });
}

/**
 * Reads display names and pictures for handles. The handles show first; a
 * handle without a card stays a handle (PST-THR-006).
 */
export function useProfileCards(handles: readonly string[]) {
  const unique = [...new Set(handles)].sort();
  return useQuery({
    queryKey: ["hub", "profile-cards", unique],
    queryFn: async () => {
      const chunks: string[][] = [];
      for (let i = 0; i < unique.length; i += maxCardHandles) {
        chunks.push(unique.slice(i, i + maxCardHandles));
      }
      const responses = await Promise.all(
        chunks.map((chunk) => hubAPI.readCards({ handles: chunk })),
      );
      return new Map<string, ProfileCard>(
        responses.flatMap((response) =>
          response.cards.map((card) => [card.handle, card] as const),
        ),
      );
    },
    retry: false,
    placeholderData: keepPreviousData,
    enabled: unique.length > 0,
  });
}

const repliesQueryKey = [...postsQueryKey, "replies"] as const;

/**
 * The 10 newest top-level replies of a post, each with its 2 newest
 * sub-replies, for its card (PST-THR-012).
 */
export function useLatestRepliesQuery(
  owner: string,
  postID: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: [...repliesQueryKey, "latest", owner, postID],
    queryFn: () =>
      hubAPI.listReplies({
        owner,
        post_id: postID,
        newest_first: true,
        limit: 10,
        sub_reply_limit: 2,
      }),
    retry: false,
    enabled,
  });
}

/**
 * One page-by-page list of replies: the top-level replies of a post, or the
 * sub-replies of one top-level reply (PST-THR-002). A page can be short; only
 * a missing next key ends the list (PST-THR-005). `fromReplyID` starts the
 * list at one reply, for a reply link (PST-THR-009).
 */
export function useRepliesQuery(
  owner: string,
  postID: string,
  parentReplyID: string | undefined,
  fromReplyID: string | undefined,
  /** First sub-replies each top-level item carries (PST-THR-013). */
  subReplyLimit?: number,
) {
  return useInfiniteQuery({
    queryKey: [
      ...repliesQueryKey,
      "list",
      owner,
      postID,
      parentReplyID ?? "",
      fromReplyID ?? "",
      subReplyLimit ?? 0,
    ],
    queryFn: ({ pageParam }) =>
      hubAPI.listReplies({
        owner,
        post_id: postID,
        ...(parentReplyID !== undefined && { parent_reply_id: parentReplyID }),
        ...(subReplyLimit !== undefined && { sub_reply_limit: subReplyLimit }),
        limit: pageSize,
        ...(pageParam !== undefined
          ? { pagination_key: pageParam }
          : fromReplyID !== undefined && { from_reply_id: fromReplyID }),
      }),
    initialPageParam: undefined as PaginationKey | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    retry: false,
  });
}

/**
 * Finds the parent of a reply that a link names (PST-THR-009). It returns
 * `null` for a top-level reply, the parent ID for a sub-reply, and `false`
 * when the reply is not there (a query cannot hold `undefined`).
 */
export function useLocateReply(
  owner: string,
  postID: string,
  replyID: string | undefined,
) {
  return useQuery({
    queryKey: [...repliesQueryKey, "locate", owner, postID, replyID ?? ""],
    queryFn: async (): Promise<string | null | false> => {
      if (replyID === undefined) return false;
      try {
        const found = await hubAPI.locateReply(
          normalizeLocateReplyRequest({
            owner,
            post_id: postID,
            reply_id: replyID,
          }),
        );
        return found.parent_reply_id ?? null;
      } catch (error) {
        if (isProblem(error, HubReplyNotFoundError.type)) return false;
        throw error;
      }
    },
    retry: false,
    staleTime: Infinity,
    enabled: replyID !== undefined,
  });
}

/**
 * Writes a reply. A `202` means the post owner's tenant has not answered yet:
 * poll the operation, then replay the same request with the same key. One key
 * lasts for one draft, so a retry after an error does not post twice.
 */
export function useReplyMutation() {
  const queryClient = useQueryClient();
  const { hold } = usePendingOperations();
  const draft = useDraftKey();
  return useMutation({
    mutationFn: async (reply: ReplyRequest) => {
      const request = normalizeReplyRequest(reply);
      const key = draft.keyFor(request);
      const release = hold();
      try {
        let result = await hubAPI.reply(request, key);
        while (isPending(result)) {
          await settle(result.operation_id);
          result = await hubAPI.reply(request, key);
        }
        return result;
      } finally {
        release();
      }
    },
    // The reload is not awaited, so the form closes when the reply answers.
    onSuccess: () => {
      draft.done();
      void queryClient.invalidateQueries({ queryKey: postsQueryKey });
    },
    onError: (error) => {
      if (error instanceof OperationStillPendingError) return;
      void queryClient.invalidateQueries({ queryKey: postsQueryKey });
    },
  });
}

function isPending(
  result: Reply | PendingOperation,
): result is PendingOperation {
  return "operation_id" in result;
}

/**
 * Applies `patch` to one reply wherever the cache holds it: in a thread list,
 * in the first sub-replies of a top-level reply, and in a card's preview. A
 * `null` removes the reply.
 */
function mapReplies(
  replies: Reply[],
  replyID: string,
  patch: (reply: Reply) => Reply | null,
): Reply[] {
  return replies.flatMap((reply) => {
    if (reply.reply_id === replyID) {
      const next = patch(reply);
      return next === null ? [] : [next];
    }
    if (reply.sub_replies === undefined) return [reply];
    return [
      { ...reply, sub_replies: mapReplies(reply.sub_replies, replyID, patch) },
    ];
  });
}

/**
 * The post owner's tenant learns of an edit or a removal after the author's
 * tenant answers, so a thread read right after the write can still show the
 * old words. These writes patch the cached threads instead of reloading them.
 */
function patchThreads(
  queryClient: QueryClient,
  replyID: string,
  patch: (reply: Reply) => Reply | null,
): void {
  const inPage = (page: ListRepliesResponse): ListRepliesResponse => ({
    ...page,
    replies: mapReplies(page.replies, replyID, patch),
  });
  queryClient.setQueriesData<InfiniteData<ListRepliesResponse>>(
    { queryKey: [...repliesQueryKey, "list"] },
    (data) => data && { ...data, pages: data.pages.map(inPage) },
  );
  queryClient.setQueriesData<ListRepliesResponse>(
    { queryKey: [...repliesQueryKey, "latest"] },
    (data) => data && inPage(data),
  );
}

/** Reloads what the author's tenant answers at once, but not the threads. */
function refreshOutsideThreads(queryClient: QueryClient) {
  return queryClient.invalidateQueries({
    queryKey: postsQueryKey,
    predicate: (query) => query.queryKey[2] !== "replies",
  });
}

/** An edit answers with `child_count` 0, so the patch keeps the real count. */
export function useEditReplyMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (request: EditReplyRequest) =>
      hubAPI.editReply(normalizeEditReplyRequest(request)),
    onSuccess: (edited) => {
      patchThreads(queryClient, edited.reply_id, (reply) => ({
        ...reply,
        body: edited.body,
        revision: edited.revision,
        edited: edited.edited,
      }));
      return refreshOutsideThreads(queryClient);
    },
  });
}

/** A removed reply with sub-replies stays as a placeholder (PST-THR-004). */
function removedReply(shown: Reply): Reply | null {
  if (shown.child_count === 0) return null;
  const { body: _body, ...rest } = shown;
  return { ...rest, state: "placeholder", revision: 1, edited: false };
}

/** Removes a reply by its ID, from a thread or from the Replies tab. */
export function useRemoveReplyMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (replyID: string) => hubAPI.removeReply({ reply_id: replyID }),
    onSuccess: (_, replyID) => {
      const removed: { parent?: string; gone: boolean } = { gone: false };
      patchThreads(queryClient, replyID, (shown) => {
        removed.parent = shown.parent_reply_id;
        const next = removedReply(shown);
        removed.gone = next === null;
        return next;
      });
      // A sub-reply that leaves the list leaves its parent's count too.
      if (removed.parent !== undefined && removed.gone) {
        patchThreads(queryClient, removed.parent, (shown) => ({
          ...shown,
          child_count: Math.max(0, shown.child_count - 1),
        }));
      }
      return refreshOutsideThreads(queryClient);
    },
  });
}

export function useHideReplyMutation() {
  const invalidate = usePostsInvalidation();
  return useMutation({
    mutationFn: (request: { hide: boolean } & HideReplyRequest) =>
      request.hide
        ? hubAPI.hideReply({
            post_id: request.post_id,
            reply_id: request.reply_id,
          })
        : hubAPI.unhideReply({
            post_id: request.post_id,
            reply_id: request.reply_id,
          }),
    onSuccess: invalidate,
  });
}

/** The replies one user wrote, newest first (PST-TAB-001). */
export function useAuthorRepliesQuery(owner: string) {
  return useInfiniteQuery({
    queryKey: [...postsQueryKey, "author-replies", owner],
    queryFn: ({ pageParam }) =>
      hubAPI.listAuthorReplies({
        owner,
        limit: pageSize,
        ...(pageParam !== undefined && { pagination_key: pageParam }),
      }),
    initialPageParam: undefined as PaginationKey | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    retry: false,
  });
}

/** A quote lands in the quoter's profile and the target's quote count. */
export function useCreateQuoteMutation() {
  const invalidate = useUncountedInvalidation();
  const draft = useDraftKey();
  return useMutation({
    mutationFn: (request: CreateQuoteRequest) => {
      const normalized = normalizeCreateQuoteRequest(request);
      return hubAPI.createQuote(normalized, draft.keyFor(normalized));
    },
    onSuccess: () => {
      draft.done();
      return invalidate();
    },
  });
}

/**
 * Repeats a post to the caller's followers (PST-RPT-003). One Idempotency-Key
 * lasts per original until a definite answer: a success or any problem
 * answers the same under the same key, so the next Repeat starts fresh. A
 * network error keeps the key and its retry replays the first request.
 */
export function useRepeatMutation() {
  const invalidate = useUncountedInvalidation();
  const draft = useDraftKey();
  return useMutation({
    mutationFn: async (request: RepeatPostRequest) => {
      const normalized = normalizeRepeatPostRequest(request);
      try {
        return await hubAPI.repeatPost(normalized, draft.keyFor(normalized));
      } catch (error) {
        if (getProblemType(error) !== undefined) draft.done();
        throw error;
      }
    },
    onSuccess: () => {
      draft.done();
      return invalidate();
    },
  });
}

/** Removes the caller's Repeat of a post (PST-RPT-005). */
export function useUndoRepeatMutation() {
  const invalidate = useUncountedInvalidation();
  return useMutation({
    mutationFn: (postID: string) => hubAPI.undoRepeat({ post_id: postID }),
    onSuccess: invalidate,
  });
}

/** The quotes of one post, newest first (PST-QTE-012). */
export function useQuotesQuery(
  owner: string,
  postID: string,
  enabled: boolean,
) {
  return useInfiniteQuery({
    queryKey: [...postsQueryKey, "quotes", owner, postID],
    queryFn: ({ pageParam }) =>
      hubAPI.listQuotes({
        owner,
        post_id: postID,
        limit: pageSize,
        ...(pageParam !== undefined && { pagination_key: pageParam }),
      }),
    initialPageParam: undefined as PaginationKey | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    retry: false,
    enabled,
  });
}
