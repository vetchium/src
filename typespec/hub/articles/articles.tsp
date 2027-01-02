import "@typespec/http";

import "../../common/authentication.tsp";
import "../../common/idempotency.tsp";
import "../../common/moderation.tsp";
import "../../common/opening_tags.tsp";
import "../../common/pagination.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/hub/articles.tsp";
import "../../problem/hub/authentication.tsp";
import "../../problem/hub/moderation.tsp";
import "../../problem/hub/posts.tsp";
import "../../problem/hub/subscriptions.tsp";
import "../posts/article_card.tsp";
import "../posts/posts.tsp";
import "../profile/public.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub.Articles;

alias ArticleID = Vetchium.Hub.Posts.PostID;

alias ArticleImage = Vetchium.Hub.Posts.ArticleImage;

/** 1 to 200 code points after trimming, without a line break or U+0000. A
 * working copy can have an empty title. */
@maxLength(200)
scalar ArticleTitle extends string;

/** Markdown of at most 200,000 code points without U+0000, whitespace kept. A
 * working copy can have an empty text. */
@maxLength(200000)
scalar ArticleBody extends string;

/** Letters, marks, and decimal digits of any script, in groups joined by
 * single hyphens, equal to its lowercase NFKC form (ART-SLG-001). */
@minLength(1)
@maxLength(80)
scalar ArticleSlug extends string;

enum ArticleState {
  Draft: "draft",
  Published: "published",
  Unpublished: "unpublished",
}

model ArticleStatus {
  article_id: ArticleID;
  state: ArticleState;
  slug?: ArticleSlug;

  /** What `autosave`, `save-version`, and `publish` must send back. */
  revision: int32;

  /** The number of the newest version, 0 when there is none. */
  latest_version: int32;

  /** The working copy differs from the newest version. */
  has_unsaved_changes: boolean;

  updated_at: utcDateTime;
  first_published_at?: utcDateTime;
}

/** The working copy (ART-RD-009). */
model MyArticle {
  ...ArticleStatus;
  title: ArticleTitle;
  body: ArticleBody;

  /** Omitted when none. */
  @maxItems(3)
  tags?: Vetchium.OpeningTagOID[];

  @maxItems(25)
  images: ArticleImage[];

  /** Set while an administrator hides the Article (MOD-PST-006). */
  moderation?: Vetchium.ModerationLabel;
}

model MyArticleSummary {
  ...ArticleStatus;
  title: ArticleTitle;

  /** Set while an administrator hides the Article (MOD-PST-006). */
  moderation?: Vetchium.ModerationLabel;
}

model ArticleVersionSummary {
  version: int32;
  title: ArticleTitle;
  created_at: utcDateTime;
}

model ArticleVersion {
  ...ArticleVersionSummary;
  body: ArticleBody;

  /** Omitted when none. */
  @maxItems(3)
  tags?: Vetchium.OpeningTagOID[];

  @maxItems(25)
  images: ArticleImage[];
}

model ArticleCounts {
  draft: int32;
  published: int32;
  unpublished: int32;

  /** The most Articles of one user, every state. */
  limit: int32;
}

/** A published Article as a reader sees it (ART-RD-005). */
model Article {
  /** A post of kind `article`. */
  post: Vetchium.Hub.Posts.Post;

  body: ArticleBody;

  @maxItems(25)
  images: ArticleImage[];
}

model CreateArticleRequest {
  title?: ArticleTitle;
}

model AutosaveArticleRequest {
  article_id: ArticleID;

  /** The revision the caller read. A stale value is a conflict. */
  revision: int32;

  title: ArticleTitle;

  /** Names at most 25 distinct images (ART-LIM-001). */
  body: ArticleBody;

  /** Absent or empty clears the tags. */
  @maxItems(3)
  tags?: Vetchium.OpeningTagOID[];
}

model SaveArticleVersionRequest {
  article_id: ArticleID;
  revision: int32;
}

model SetArticleSlugRequest {
  article_id: ArticleID;
  slug: ArticleSlug;
}

model PublishArticleRequest {
  article_id: ArticleID;
  revision: int32;

  /** Default true on the first publish. */
  allow_replies?: boolean;
}

model UnpublishArticleRequest {
  article_id: ArticleID;
}

model DeleteArticleRequest {
  article_id: ArticleID;
}

model ListMyArticlesRequest {
  state?: ArticleState;
  pagination_key?: Vetchium.PaginationKey;

  /** Default 20. */
  @minValue(1)
  @maxValue(50)
  limit?: int32;
}

model ListMyArticlesResponse {
  /** By last change, newest first. */
  articles: MyArticleSummary[];

  next_pagination_key?: Vetchium.PaginationKey;
}

model GetMyArticleRequest {
  article_id: ArticleID;
}

model ListArticleVersionsRequest {
  article_id: ArticleID;
}

model ListArticleVersionsResponse {
  /** Newest first. */
  @maxItems(10)
  versions: ArticleVersionSummary[];
}

model GetArticleVersionRequest {
  article_id: ArticleID;

  @minValue(1)
  version: int32;
}

model GetArticleRequest {
  owner: Vetchium.Hub.Profile.ProfileAddress;
  slug: ArticleSlug;
}

alias ArticleErrors =
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.HubAuthenticationRequiredErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse;

alias OwnArticleErrors =
  | ArticleErrors
  | Vetchium.Problem.HubArticleNotFoundErrorResponse;

alias OK<T> = {
  @statusCode status_code: 200;
  @header("Cache-Control") cache_control: "no-store";
  @body body: T;
};

alias Created<T> = {
  @statusCode status_code: 201;
  @header("Cache-Control") cache_control: "no-store";
  @body body: T;
};

alias NoContent = {
  @statusCode status_code: 204;
  @header("Cache-Control") cache_control: "no-store";
};

alias ArticleImageContentType = "image/jpeg" | "image/png";

@route("/api/hub/articles")
@tag("Hub articles")
@useAuth(BearerAuth)
interface ArticleOperations {
  /** Creates a draft. A repeat with the same key replays the stored
   * response. */
  @route("/create")
  @post
  @TypeSpec.OpenAPI.extension("x-vetchium-idempotency-replay-seconds", 86400)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-idempotency-binding",
    #[
      "operation",
      "authenticated-principal",
      "canonical-request-digest",
      "idempotency-key"
    ]
  )
  create(
    @header("Idempotency-Key") idempotency_key: Vetchium.IdempotencyKey,
    @body request: CreateArticleRequest,
  ):
    | Created<MyArticle>
    | ArticleErrors
    | Vetchium.Problem.HubPlanRequiredErrorResponse
    | Vetchium.Problem.HubArticleLimitReachedErrorResponse
    | Vetchium.Problem.IdempotencyKeyConflictErrorResponse;

  /** Replaces the working copy. It makes no version. */
  @route("/autosave")
  @post
  autosave(@body request: AutosaveArticleRequest):
    | OK<ArticleStatus>
    | OwnArticleErrors
    | Vetchium.Problem.HubArticleConflictErrorResponse
    | Vetchium.Problem.HubPlanRequiredErrorResponse
    | Vetchium.Problem.HubPostTagUnknownErrorResponse
    | Vetchium.Problem.HubContentHiddenErrorResponse;

  /** Copies the working copy into a new version. Readers of a published
   * Article see it at once. */
  @route("/save-version")
  @post
  @TypeSpec.OpenAPI.extension("x-vetchium-idempotency-replay-seconds", 86400)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-idempotency-binding",
    #[
      "operation",
      "authenticated-principal",
      "canonical-request-digest",
      "idempotency-key"
    ]
  )
  saveVersion(
    @header("Idempotency-Key") idempotency_key: Vetchium.IdempotencyKey,
    @body request: SaveArticleVersionRequest,
  ):
    | OK<ArticleStatus>
    | OwnArticleErrors
    | Vetchium.Problem.HubArticleConflictErrorResponse
    | Vetchium.Problem.HubArticleIncompleteErrorResponse
    | Vetchium.Problem.HubPlanRequiredErrorResponse
    | Vetchium.Problem.IdempotencyKeyConflictErrorResponse
    | Vetchium.Problem.HubContentHiddenErrorResponse;

  @route("/set-slug")
  @post
  setSlug(@body request: SetArticleSlugRequest):
    | OK<ArticleStatus>
    | OwnArticleErrors
    | Vetchium.Problem.HubArticleSlugTakenErrorResponse
    | Vetchium.Problem.HubPlanRequiredErrorResponse
    | Vetchium.Problem.HubContentHiddenErrorResponse;

  @route("/publish")
  @post
  publish(@body request: PublishArticleRequest):
    | OK<ArticleStatus>
    | OwnArticleErrors
    | Vetchium.Problem.HubArticleConflictErrorResponse
    | Vetchium.Problem.HubArticleIncompleteErrorResponse
    | Vetchium.Problem.HubPlanRequiredErrorResponse
    | Vetchium.Problem.HubPostLimitReachedErrorResponse
    | Vetchium.Problem.HubContentHiddenErrorResponse;

  /** Hides the Article and keeps its replies, quotes, and counts. */
  @route("/unpublish")
  @post
  unpublish(@body request: UnpublishArticleRequest):
    | NoContent
    | OwnArticleErrors
    | Vetchium.Problem.HubContentHiddenErrorResponse;

  /** Removes the Article for good. */
  @route("/delete")
  @post
  delete(@body request: DeleteArticleRequest): NoContent | OwnArticleErrors;

  @route("/list-mine")
  @post
  listMine(@body request: ListMyArticlesRequest):
    | OK<ListMyArticlesResponse>
    | ArticleErrors
    | Vetchium.Problem.InvalidPaginationKeyErrorResponse;

  @route("/count-mine")
  @post
  countMine():
    | OK<ArticleCounts>
    | Vetchium.Problem.HubAuthenticationRequiredErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;

  @route("/get-mine")
  @post
  getMine(@body request: GetMyArticleRequest): OK<MyArticle> | OwnArticleErrors;

  @route("/list-versions")
  @post
  listVersions(@body request: ListArticleVersionsRequest):
    | OK<ListArticleVersionsResponse>
    | OwnArticleErrors;

  @route("/get-version")
  @post
  getVersion(@body request: GetArticleVersionRequest):
    | OK<ArticleVersion>
    | OwnArticleErrors;

  @route("/upload-image")
  @post
  @TypeSpec.OpenAPI.extension("x-vetchium-idempotency-replay-seconds", 86400)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-idempotency-binding",
    #[
      "operation",
      "authenticated-principal",
      "canonical-request-digest",
      "idempotency-key"
    ]
  )
  uploadImage(
    @header("Idempotency-Key") idempotency_key: Vetchium.IdempotencyKey,
    @header("Content-Type") content_type: ArticleImageContentType,

    /** Reject before decoding when the request exceeds 8,388,608 bytes. */
    @body body: bytes,
  ):
    | Created<ArticleImage>
    | Vetchium.Problem.ValidationFailedErrorResponse
    | Vetchium.Problem.HubAuthenticationRequiredErrorResponse
    | Vetchium.Problem.HubPlanRequiredErrorResponse
    | Vetchium.Problem.HubArticleImageTooLargeErrorResponse
    | Vetchium.Problem.HubArticleImageInvalidErrorResponse
    | Vetchium.Problem.HubArticleImageLimitReachedErrorResponse
    | Vetchium.Problem.IdempotencyKeyConflictErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;

  /** Reads a published Article at the author's address and slug. */
  @route("/get")
  @post
  get(@body request: GetArticleRequest):
    | OK<Article>
    | ArticleErrors
    | Vetchium.Problem.HubPostNotFoundErrorResponse
    | Vetchium.Problem.HubPostUnavailableErrorResponse;
}
