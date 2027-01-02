import type { ModerationLabel } from "../../common/moderation.ts";
import type { PaginationKey } from "../../common/pagination.ts";
import { isProfileAddress, type ProfileAddress } from "../profile/public.ts";
import type { HubHandle } from "../types.ts";
import { isBody, isPostID, type PostID, validatePage } from "./posts.ts";

export type ThreadReplyState = "live" | "hidden" | "placeholder";

export const threadReplyStates: readonly ThreadReplyState[] = [
  "live",
  "hidden",
  "placeholder",
];

export function isThreadReplyState(value: unknown): value is ThreadReplyState {
  return threadReplyStates.includes(value as ThreadReplyState);
}

export interface Reply {
  reply_id: PostID;
  post_id: PostID;
  parent_reply_id?: PostID;
  author_handle: HubHandle;
  /** Absent for a placeholder. */
  body?: string;
  state: ThreadReplyState;
  child_count: number;
  revision: number;
  edited: boolean;
  created_at: string;
  /** The reply's author blocked the viewer, from the viewer's relationship
   * copy (PST-THR-010). */
  blocked_by_author: boolean;
  /** The permanent handle of the author of the sub-reply this one answers
   * (PST-THR-014). */
  reply_to_handle?: HubHandle;
  /** The first sub-replies of a top-level reply in the order of the list: the
   * oldest, or with `newest_first` the newest (PST-THR-013). */
  sub_replies?: Reply[];
  /** Set only when the viewer wrote the reply and an administrator hid it
   * (MOD-PST-005). */
  moderation?: ModerationLabel;
}

/** The `Idempotency-Key` header travels beside this body. */
export interface ReplyRequest {
  owner: ProfileAddress;
  post_id: PostID;
  parent_reply_id?: PostID;
  /** The sub-reply of `parent_reply_id` this reply answers (PST-RPL-017). */
  reply_to_reply_id?: PostID;
  body: string;
}

export function normalizeReplyRequest(request: ReplyRequest): ReplyRequest {
  return {
    ...request,
    owner: request.owner.trim(),
    body: request.body.trim(),
  };
}

export function validateReplyRequest(request: ReplyRequest): string[] {
  const fields: string[] = [];
  if (!isProfileAddress(request.owner)) fields.push("owner");
  if (!isPostID(request.post_id)) fields.push("post_id");
  if (
    request.parent_reply_id !== undefined &&
    !isPostID(request.parent_reply_id)
  )
    fields.push("parent_reply_id");
  if (
    request.reply_to_reply_id !== undefined &&
    (!isPostID(request.reply_to_reply_id) ||
      request.parent_reply_id === undefined)
  )
    fields.push("reply_to_reply_id");
  if (!isBody(request.body)) fields.push("body");
  return fields;
}

export interface EditReplyRequest {
  reply_id: PostID;
  body: string;
  revision: number;
}

export function normalizeEditReplyRequest(
  request: EditReplyRequest,
): EditReplyRequest {
  return { ...request, body: request.body.trim() };
}

export function validateEditReplyRequest(request: EditReplyRequest): string[] {
  const fields: string[] = [];
  if (!isPostID(request.reply_id)) fields.push("reply_id");
  if (!isBody(request.body)) fields.push("body");
  if (!Number.isInteger(request.revision) || request.revision < 1)
    fields.push("revision");
  return fields;
}

export interface RemoveReplyRequest {
  reply_id: PostID;
}

export function validateRemoveReplyRequest(
  request: RemoveReplyRequest,
): string[] {
  return isPostID(request.reply_id) ? [] : ["reply_id"];
}

/** The body of `/hide-reply` and `/unhide-reply`. */
export interface HideReplyRequest {
  post_id: PostID;
  reply_id: PostID;
}

export function validateHideReplyRequest(request: HideReplyRequest): string[] {
  const fields: string[] = [];
  if (!isPostID(request.post_id)) fields.push("post_id");
  if (!isPostID(request.reply_id)) fields.push("reply_id");
  return fields;
}

export interface ListRepliesRequest {
  owner: ProfileAddress;
  post_id: PostID;
  parent_reply_id?: PostID;
  /** Starts the page at this reply of the list (PST-THR-009). */
  from_reply_id?: PostID;
  /** Lists newest first, not with `from_reply_id` (PST-THR-011). */
  newest_first?: boolean;
  pagination_key?: PaginationKey;
  limit?: number;
  /** How many first sub-replies each top-level item carries, 0 to 3, the
   * oldest or with `newest_first` the newest, not with `parent_reply_id`
   * (PST-THR-013). */
  sub_reply_limit?: number;
}

export const maxSubReplyLimit = 3;

export function normalizeListRepliesRequest(
  request: ListRepliesRequest,
): ListRepliesRequest {
  return { ...request, owner: request.owner.trim() };
}

export function validateListRepliesRequest(
  request: ListRepliesRequest,
): string[] {
  const fields: string[] = [];
  if (!isProfileAddress(request.owner)) fields.push("owner");
  if (!isPostID(request.post_id)) fields.push("post_id");
  if (
    request.parent_reply_id !== undefined &&
    !isPostID(request.parent_reply_id)
  )
    fields.push("parent_reply_id");
  return [
    ...fields,
    ...validateFrom(request.from_reply_id, request.pagination_key),
    ...validateOrder(request.newest_first, request.from_reply_id),
    ...validateSubReplyLimit(request.sub_reply_limit, request.parent_reply_id),
    ...validatePage(request.pagination_key, request.limit),
  ];
}

/** A limit from 0 to 3, and none on a sub-reply list (PST-THR-013). */
export function validateSubReplyLimit(
  limit: number | undefined,
  parent: PostID | undefined,
): string[] {
  return limit !== undefined &&
    (!Number.isInteger(limit) ||
      limit < 0 ||
      limit > maxSubReplyLimit ||
      parent !== undefined)
    ? ["sub_reply_limit"]
    : [];
}

/** A page starts at a reply or after a key, never both. */
export function validateFrom(
  from: PostID | undefined,
  key: PaginationKey | undefined,
): string[] {
  return from !== undefined && (!isPostID(from) || key !== undefined)
    ? ["from_reply_id"]
    : [];
}

export interface ListRepliesResponse {
  replies: Reply[];
  next_pagination_key?: PaginationKey;
}

export type AuthorReplyState = "live" | "post_removed";

export const authorReplyStates: readonly AuthorReplyState[] = [
  "live",
  "post_removed",
];

export function isAuthorReplyState(value: unknown): value is AuthorReplyState {
  return value === "live" || value === "post_removed";
}

/** A reply as the Replies tab shows it. It never holds post words. */
export interface AuthorReply {
  reply_id: PostID;
  post_id: PostID;
  post_owner_handle: HubHandle;
  /** Absent when `state` is `post_removed`. */
  body?: string;
  state: AuthorReplyState;
  edited: boolean;
  created_at: string;
  /** Set only on the author's own tab, for a hidden reply (MOD-PST-006). */
  moderation?: ModerationLabel;
}

/** Names one reply of one post, for a reply link (PST-THR-009). */
export interface LocateReplyRequest {
  owner: ProfileAddress;
  post_id: PostID;
  reply_id: PostID;
}

export function normalizeLocateReplyRequest(
  request: LocateReplyRequest,
): LocateReplyRequest {
  return { ...request, owner: request.owner.trim() };
}

export function validateLocateReplyRequest(
  request: LocateReplyRequest,
): string[] {
  const fields: string[] = [];
  if (!isProfileAddress(request.owner)) fields.push("owner");
  if (!isPostID(request.post_id)) fields.push("post_id");
  if (!isPostID(request.reply_id)) fields.push("reply_id");
  return fields;
}

export interface LocateReplyResponse {
  reply_id: PostID;
  parent_reply_id?: PostID;
}

export interface ListAuthorRepliesRequest {
  owner: ProfileAddress;
  pagination_key?: PaginationKey;
  limit?: number;
}

export function normalizeListAuthorRepliesRequest(
  request: ListAuthorRepliesRequest,
): ListAuthorRepliesRequest {
  return { ...request, owner: request.owner.trim() };
}

export function validateListAuthorRepliesRequest(
  request: ListAuthorRepliesRequest,
): string[] {
  const fields: string[] = [];
  if (!isProfileAddress(request.owner)) fields.push("owner");
  return [...fields, ...validatePage(request.pagination_key, request.limit)];
}

export interface ListAuthorRepliesResponse {
  replies: AuthorReply[];
  muted: boolean;
  next_pagination_key?: PaginationKey;
}

/** Refuses a start reply on a newest-first list. */
export function validateOrder(
  newestFirst: boolean | undefined,
  from: PostID | undefined,
): string[] {
  return newestFirst === true && from !== undefined ? ["newest_first"] : [];
}
