import type { Details } from "../details.ts";

export const HubArticleNotFoundError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-article-not-found",
  title: "Hub article not found",
  status: 404,
  detail: "You have no Article with that ID",
};

export const HubArticleConflictError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-article-conflict",
  title: "Hub article conflict",
  status: 409,
  detail: "The Article changed since you opened it",
};

export const HubArticleSlugTakenError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-article-slug-taken",
  title: "Hub article slug taken",
  status: 409,
  detail: "Another of your Articles has that slug",
};

export const HubArticleLimitReachedError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-article-limit-reached",
  title: "Hub article limit reached",
  status: 429,
  detail: "You reached your limit of Articles",
};

/** A field an Article needs before readers see it (ART-PUB-001). */
export type HubArticleRequiredField = "slug" | "title" | "body";

export const HubArticleIncompleteErrorType =
  "vetchium-problem-details/hub-article-incomplete";

export interface HubArticleIncompleteDetails extends Details {
  type: typeof HubArticleIncompleteErrorType;
  /** Every missing field. */
  missing: HubArticleRequiredField[];
}

export const HubArticleImageInvalidError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-article-image-invalid",
  title: "Invalid Article image",
  status: 422,
  detail: "The image format or dimensions are not supported",
};

export const HubArticleImageTooLargeError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-article-image-too-large",
  title: "Article image too large",
  status: 413,
  detail: "The image exceeds the eight-megabyte limit",
};

export const HubArticleImageLimitReachedError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-article-image-limit-reached",
  title: "Hub article image limit reached",
  status: 429,
  detail: "Too many of your uploaded images are in no Article. Try again later",
};
