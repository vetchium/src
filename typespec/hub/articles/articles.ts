import type { ModerationLabel } from "../../common/moderation.ts";
import type { OpeningTagOID } from "../../common/opening_tags.ts";
import {
  isPaginationKey,
  type PaginationKey,
} from "../../common/pagination.ts";
import type { ArticleImage } from "../posts/article_card.ts";
import {
  isPostID,
  type Post,
  type PostID,
  validateTags,
} from "../posts/posts.ts";
import { isProfileAddress, type ProfileAddress } from "../profile/public.ts";

export type { ArticleImage };

/* The limits of ART-LIM-001. No other code repeats these numbers. */
export const MaxTitleLength = 200;
export const MaxBodyLength = 200_000;
export const MaxSlugLength = 80;
/** The most Articles of one user, every state. */
export const MaxArticles = 200;
/** The most distinct images in one text. */
export const MaxImages = 25;
export const MaxVersions = 10;
/** The most unused images of one user. */
export const MaxUnusedImages = 50;
export const MaxImageBytes = 8_388_608;
/** The most code points of an excerpt (ART-RD-003). */
export const ExcerptLength = 1000;

export const defaultListLimit = 20;
export const maxListLimit = 50;

export type ArticleID = PostID;

export type ArticleState = "draft" | "published" | "unpublished";

export const articleStates: readonly ArticleState[] = [
  "draft",
  "published",
  "unpublished",
];

export function isArticleState(value: unknown): value is ArticleState {
  return articleStates.includes(value as ArticleState);
}

/** Reports a trimmed title of at most 200 code points without a line break or
 * U+0000. It can be empty, as in a working copy. */
export function isTitle(value: string): boolean {
  return (
    [...value].length <= MaxTitleLength &&
    value.trim() === value &&
    !["\u0000", "\n", "\v", "\f", "\r", "\u0085", "\u2028", "\u2029"].some(
      (character) => value.includes(character),
    )
  );
}

/** Reports a text of at most 200,000 code points without U+0000. It can be
 * empty, as in a working copy. */
export function isBody(value: string): boolean {
  return [...value].length <= MaxBodyLength && !value.includes("\u0000");
}

/** Lowercases, then applies NFKC (ART-SLG-001). */
export function normalizeSlug(value: string): string {
  return value.toLowerCase().normalize("NFKC");
}

const slugPattern = /^[\p{L}\p{M}\p{Nd}]+(?:-[\p{L}\p{M}\p{Nd}]+)*$/u;
// Uppercase and titlecase letters, and the letters and marks of no width.
const refusedInSlug = /[\p{Lu}\p{Lt}\p{Default_Ignorable_Code_Point}]/u;

/** Reports 1 to 80 code points of letters, marks, and decimal digits in groups
 * joined by single hyphens, equal to the normalized form. */
export function isSlug(value: string): boolean {
  return (
    [...value].length <= MaxSlugLength &&
    slugPattern.test(value) &&
    !refusedInSlug.test(value) &&
    normalizeSlug(value) === value
  );
}

/** The slug the editor proposes for a title. It is empty when the title has no
 * letter or digit. */
export function suggestSlug(title: string): string {
  // NFKC can produce an uppercase letter, which the second pass lowers.
  const hyphenated = normalizeSlug(normalizeSlug(title))
    .replace(
      /(?:[^\p{L}\p{M}\p{Nd}]|[\p{Lu}\p{Lt}\p{Default_Ignorable_Code_Point}])+/gu,
      "-",
    )
    .replace(/^-|-$/g, "");
  return [...hyphenated].slice(0, MaxSlugLength).join("").replace(/-$/, "");
}

const imageReference =
  /article-image:([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})/g;

/** The distinct image IDs a text names, code blocks included, in order of
 * first use (ART-IMG-001). */
export function ArticleImageIDs(body: string): string[] {
  return [
    ...new Set(
      Array.from(body.matchAll(imageReference), (match) => String(match[1])),
    ),
  ];
}

export interface ArticleStatus {
  article_id: ArticleID;
  state: ArticleState;
  slug?: string;
  revision: number;
  /** 0 when there is no version. */
  latest_version: number;
  /** The working copy differs from the newest version. */
  has_unsaved_changes: boolean;
  updated_at: string;
  first_published_at?: string;
}

export interface MyArticle extends ArticleStatus {
  title: string;
  body: string;
  tags?: OpeningTagOID[];
  images: ArticleImage[];
  /** Set while an administrator hides the Article (MOD-PST-006). */
  moderation?: ModerationLabel;
}

export interface MyArticleSummary extends ArticleStatus {
  title: string;
  moderation?: ModerationLabel;
}

export interface ArticleVersionSummary {
  version: number;
  title: string;
  created_at: string;
}

export interface ArticleVersion extends ArticleVersionSummary {
  body: string;
  tags?: OpeningTagOID[];
  images: ArticleImage[];
}

export interface ArticleCounts {
  draft: number;
  published: number;
  unpublished: number;
  limit: number;
}

/** A published Article as a reader sees it (ART-RD-005). */
export interface Article {
  /** A post of kind `article`. */
  post: Post;
  body: string;
  images: ArticleImage[];
}

export interface CreateArticleRequest {
  title?: string;
}

export function normalizeCreateArticleRequest(
  request: CreateArticleRequest,
): CreateArticleRequest {
  if (request.title === undefined) return { ...request };
  return { ...request, title: request.title.trim() };
}

export function validateCreateArticleRequest(
  request: CreateArticleRequest,
): string[] {
  return request.title !== undefined && !isTitle(request.title)
    ? ["title"]
    : [];
}

export interface AutosaveArticleRequest {
  article_id: ArticleID;
  revision: number;
  title: string;
  body: string;
  /** Absent or empty clears the tags. */
  tags?: OpeningTagOID[];
}

export function normalizeAutosaveArticleRequest(
  request: AutosaveArticleRequest,
): AutosaveArticleRequest {
  return { ...request, title: request.title.trim() };
}

function validateID(id: ArticleID): string[] {
  return isPostID(id) ? [] : ["article_id"];
}

function isPositive(value: number): boolean {
  return Number.isInteger(value) && value >= 1;
}

function validateRevision(id: ArticleID, revision: number): string[] {
  const fields = validateID(id);
  if (!isPositive(revision)) fields.push("revision");
  return fields;
}

export function validateAutosaveArticleRequest(
  request: AutosaveArticleRequest,
): string[] {
  const fields = validateRevision(request.article_id, request.revision);
  if (!isTitle(request.title)) fields.push("title");
  if (!isBody(request.body) || ArticleImageIDs(request.body).length > MaxImages)
    fields.push("body");
  return [...fields, ...validateTags(request.tags)];
}

export interface SaveArticleVersionRequest {
  article_id: ArticleID;
  revision: number;
}

export function validateSaveArticleVersionRequest(
  request: SaveArticleVersionRequest,
): string[] {
  return validateRevision(request.article_id, request.revision);
}

export interface SetArticleSlugRequest {
  article_id: ArticleID;
  slug: string;
}

export function validateSetArticleSlugRequest(
  request: SetArticleSlugRequest,
): string[] {
  const fields = validateID(request.article_id);
  if (!isSlug(request.slug)) fields.push("slug");
  return fields;
}

export interface PublishArticleRequest {
  article_id: ArticleID;
  revision: number;
  allow_replies?: boolean;
}

export function validatePublishArticleRequest(
  request: PublishArticleRequest,
): string[] {
  return validateRevision(request.article_id, request.revision);
}

export interface UnpublishArticleRequest {
  article_id: ArticleID;
}

export function validateUnpublishArticleRequest(
  request: UnpublishArticleRequest,
): string[] {
  return validateID(request.article_id);
}

export interface DeleteArticleRequest {
  article_id: ArticleID;
}

export function validateDeleteArticleRequest(
  request: DeleteArticleRequest,
): string[] {
  return validateID(request.article_id);
}

export interface ListMyArticlesRequest {
  state?: ArticleState;
  pagination_key?: PaginationKey;
  limit?: number;
}

export function validateListMyArticlesRequest(
  request: ListMyArticlesRequest,
): string[] {
  const fields: string[] = [];
  if (request.state !== undefined && !isArticleState(request.state))
    fields.push("state");
  if (
    request.pagination_key !== undefined &&
    !isPaginationKey(request.pagination_key)
  )
    fields.push("pagination_key");
  if (
    request.limit !== undefined &&
    (!isPositive(request.limit) || request.limit > maxListLimit)
  )
    fields.push("limit");
  return fields;
}

export interface ListMyArticlesResponse {
  articles: MyArticleSummary[];
  next_pagination_key?: PaginationKey;
}

export interface GetMyArticleRequest {
  article_id: ArticleID;
}

export function validateGetMyArticleRequest(
  request: GetMyArticleRequest,
): string[] {
  return validateID(request.article_id);
}

export interface ListArticleVersionsRequest {
  article_id: ArticleID;
}

export function validateListArticleVersionsRequest(
  request: ListArticleVersionsRequest,
): string[] {
  return validateID(request.article_id);
}

export interface ListArticleVersionsResponse {
  versions: ArticleVersionSummary[];
}

export interface GetArticleVersionRequest {
  article_id: ArticleID;
  version: number;
}

export function validateGetArticleVersionRequest(
  request: GetArticleVersionRequest,
): string[] {
  const fields = validateID(request.article_id);
  if (!isPositive(request.version)) fields.push("version");
  return fields;
}

export const ImageJPEG = "image/jpeg" as const;
export const ImagePNG = "image/png" as const;
export type ImageContentType = typeof ImageJPEG | typeof ImagePNG;

export function isImageContentType(value: string): value is ImageContentType {
  return value === ImageJPEG || value === ImagePNG;
}

export interface UploadImageRequest {
  content_type: ImageContentType;
  body: Uint8Array;
}

export function validateUploadImageRequest(
  request: UploadImageRequest,
): string[] {
  const fields: string[] = [];
  if (!isImageContentType(request.content_type)) fields.push("content_type");
  if (request.body.byteLength === 0 || request.body.byteLength > MaxImageBytes)
    fields.push("body");
  return fields;
}

export interface GetArticleRequest {
  owner: ProfileAddress;
  slug: string;
}

export function normalizeGetArticleRequest(
  request: GetArticleRequest,
): GetArticleRequest {
  return { ...request, owner: request.owner.trim() };
}

export function validateGetArticleRequest(
  request: GetArticleRequest,
): string[] {
  const fields: string[] = [];
  if (!isProfileAddress(request.owner)) fields.push("owner");
  if (!isSlug(request.slug)) fields.push("slug");
  return fields;
}
