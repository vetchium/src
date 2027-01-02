import type { DisplayName } from "../../common/localization.ts";
import type { ModerationLabel } from "../../common/moderation.ts";
import {
  isOpeningTagOID,
  type OpeningTagOID,
} from "../../common/opening_tags.ts";
import type { PaginationKey } from "../../common/pagination.ts";
import { isPaginationKey } from "../../common/pagination.ts";
import type { HubAlias } from "../../directory/directory.ts";
import { isProfileAddress, type ProfileAddress } from "../profile/public.ts";
import type { HubHandle } from "../types.ts";
import type { ArticleCard } from "./article_card.ts";
import type { PostEmbed, QuoteTarget } from "./quotes.ts";

export const defaultLimit = 20;
export const maxLimit = 50;
/** The most tags on a post or quote (PST-TAG-001). */
export const maxPostTags = 3;
/** The most code points in a post or reply body (PST-GEN-003). */
export const MaxBodyLength = 512;

export type PostID = string;

export type PostKind = "post" | "quote" | "article";

export const postKinds: readonly PostKind[] = ["post", "quote", "article"];

/** The only kind a list filters on (ART-RD-006). */
export type ListPostKind = Extract<PostKind, "article">;

export function isListPostKind(value: unknown): boolean {
  return value === undefined || value === "article";
}

export function isPostID(value: unknown): value is PostID {
  return typeof value === "string" && /^[0-9a-v]{20}[0-9a-z]{20}$/.test(value);
}

/** Reports trimmed text of 1 to 512 code points without U+0000. */
export function isBody(value: string): boolean {
  const size = [...value].length;
  return (
    size >= 1 &&
    size <= MaxBodyLength &&
    value.trim() === value &&
    !value.includes("\u0000")
  );
}

/** Reports `tags` and `tags.<index>` for a malformed OID, a repeat, or more
 * than `maxPostTags` (PST-TAG-002). */
export function validateTags(tags: OpeningTagOID[] | undefined): string[] {
  const fields: string[] = [];
  if (tags === undefined) return fields;
  if (tags.length > maxPostTags) fields.push("tags");
  const seen = new Set<string>();
  for (const [index, tag] of tags.entries()) {
    if (typeof tag !== "string" || !isOpeningTagOID(tag) || seen.has(tag))
      fields.push(`tags.${index}`);
    seen.add(tag);
  }
  return fields;
}

export interface PostOwner {
  handle: HubHandle;
  alias?: HubAlias;
  display_name: DisplayName;
  picture_url?: string;
}

// T23 adds quote_target and embed.
/**
 * A post as an embed shows it: no `embed` of its own (PST-QTE-010). A quote
 * inside an embed keeps only `quote_target`.
 */
export interface EmbeddedPost {
  post_id: PostID;
  owner: PostOwner;
  kind: PostKind;
  /** Absent only when `kind` is `article` (ART-RD-002). */
  body?: string;
  /** Present only when `kind` is `article`. */
  article?: ArticleCard;
  allow_replies: boolean;
  /** Omitted when none (PST-TAG-001). */
  tags?: OpeningTagOID[];
  reply_count: number;
  quote_count: number;
  /** Live Repeats of this post, counted in the owner's tenant
   * (PST-RPT-008). */
  repeat_count: number;
  revision: number;
  edited: boolean;
  created_at: string;
  edited_at?: string;
  /** The owner blocked the viewer, from the viewer's relationship copy
   * (PST-REL-008). */
  blocked_by_owner: boolean;
  /** Set when `kind` is `quote`. */
  quote_target?: QuoteTarget;
}

/** The user who repeated the post an item shows (PST-RPT-013). */
export interface RepeatedBy {
  handle: HubHandle;
  repeated_at: string;
}

export interface Post extends EmbeddedPost {
  /** The viewer's own tenant holds a live Repeat of this post by the viewer
   * (PST-RPT-008). */
  viewer_repeated: boolean;
  /** Set on a Timeline or Posts-tab item that is a Repeat of this post
   * (PST-RPT-013). */
  repeated_by?: RepeatedBy;
  /** The quote target as read at response time (PST-QTE-009). */
  embed?: PostEmbed;
  /** Set only on the author's own read of a hidden post (MOD-PST-006). */
  moderation?: ModerationLabel;
}

export interface CreatePostRequest {
  body: string;
  /** Default true. */
  allow_replies?: boolean;
  tags?: OpeningTagOID[];
}

export function normalizeCreatePostRequest(
  request: CreatePostRequest,
): CreatePostRequest {
  return { ...request, body: request.body.trim() };
}

export function validateCreatePostRequest(
  request: CreatePostRequest,
): string[] {
  const fields: string[] = [];
  if (!isBody(request.body)) fields.push("body");
  fields.push(...validateTags(request.tags));
  return fields;
}

export interface EditPostRequest {
  post_id: PostID;
  body: string;
  revision: number;
  /** Absent or empty clears the tags. */
  tags?: OpeningTagOID[];
}

export function normalizeEditPostRequest(
  request: EditPostRequest,
): EditPostRequest {
  return { ...request, body: request.body.trim() };
}

export function validateEditPostRequest(request: EditPostRequest): string[] {
  const fields: string[] = [];
  if (!isPostID(request.post_id)) fields.push("post_id");
  if (!isBody(request.body)) fields.push("body");
  if (!Number.isInteger(request.revision) || request.revision < 1)
    fields.push("revision");
  fields.push(...validateTags(request.tags));
  return fields;
}

export interface RemovePostRequest {
  post_id: PostID;
}

export function validateRemovePostRequest(
  request: RemovePostRequest,
): string[] {
  return isPostID(request.post_id) ? [] : ["post_id"];
}

export interface SetPostRepliesRequest {
  post_id: PostID;
  allow_replies: boolean;
}

export function validateSetPostRepliesRequest(
  request: SetPostRepliesRequest,
): string[] {
  return isPostID(request.post_id) ? [] : ["post_id"];
}

/** Reports the invalid fields of a pagination key and limit. */
export function validatePage(
  paginationKey: PaginationKey | undefined,
  limit: number | undefined,
): string[] {
  const fields: string[] = [];
  if (paginationKey !== undefined && !isPaginationKey(paginationKey))
    fields.push("pagination_key");
  if (
    limit !== undefined &&
    (!Number.isInteger(limit) || limit < 1 || limit > maxLimit)
  )
    fields.push("limit");
  return fields;
}

export interface ListPostsRequest {
  owner: ProfileAddress;
  kind?: ListPostKind;
  pagination_key?: PaginationKey;
  limit?: number;
}

export function normalizeListPostsRequest(
  request: ListPostsRequest,
): ListPostsRequest {
  return { ...request, owner: request.owner.trim() };
}

export function validateListPostsRequest(request: ListPostsRequest): string[] {
  const fields: string[] = [];
  if (!isProfileAddress(request.owner)) fields.push("owner");
  if (!isListPostKind(request.kind)) fields.push("kind");
  return [...fields, ...validatePage(request.pagination_key, request.limit)];
}

export interface GetPostRequest {
  owner: ProfileAddress;
  post_id: PostID;
}

export function normalizeGetPostRequest(
  request: GetPostRequest,
): GetPostRequest {
  return { ...request, owner: request.owner.trim() };
}

export function validateGetPostRequest(request: GetPostRequest): string[] {
  const fields: string[] = [];
  if (!isProfileAddress(request.owner)) fields.push("owner");
  if (!isPostID(request.post_id)) fields.push("post_id");
  return fields;
}

export interface ListPostsResponse {
  posts: Post[];
  muted: boolean;
  next_pagination_key?: PaginationKey;
}
