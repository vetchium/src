import "@typespec/http";

import "../../common/authentication.tsp";
import "../../common/localization.tsp";
import "../../common/moderation.tsp";
import "../../common/opening_tags.tsp";
import "../../common/pagination.tsp";
import "../../directory/directory.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/hub/authentication.tsp";
import "../../problem/hub/moderation.tsp";
import "../../problem/hub/posts.tsp";
import "../../problem/hub/profile.tsp";
import "../../problem/hub/subscriptions.tsp";
import "../types.tsp";
import "../profile/public.tsp";
import "./article_card.tsp";
import "./quotes.tsp";
import "./repeats.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub.Posts;

/** A post ID: a 20-character XID, then 20 random characters (PST-ID-001). */
@pattern("^[0-9a-v]{20}[0-9a-z]{20}$")
scalar PostID extends string;

/** Plain text of 1 to 512 code points after trimming, without U+0000. */
@maxLength(512)
scalar PostBody extends string;

enum PostKind {
  Post: "post",
  Quote: "quote",
  Article: "article",
}

/** The owner card fields come from the owner's tenant at read time. */
model PostOwner {
  handle: Vetchium.Hub.HubHandle;
  `alias`?: Vetchium.Directory.HubAlias;
  display_name: Vetchium.DisplayName;
  picture_url?: url;
}

/**
 * A post as an embed shows it: the `Post` fields without its own `embed`
 * (PST-QTE-010). A quote inside an embed keeps only `quote_target`.
 */
model EmbeddedPost {
  post_id: PostID;
  owner: PostOwner;
  kind: PostKind;

  /** Absent only when `kind` is `article` (ART-RD-002). */
  body?: PostBody;

  /** Present only when `kind` is `article`. */
  article?: ArticleCard;

  allow_replies: boolean;

  /** Omitted when none (PST-TAG-001). */
  @maxItems(3)
  tags?: Vetchium.OpeningTagOID[];

  reply_count: int32;
  quote_count: int32;

  /** Live Repeats of this post, counted in the owner's tenant (PST-RPT-008). */
  repeat_count: int32;

  revision: int32;
  edited: boolean;
  created_at: utcDateTime;
  edited_at?: utcDateTime;

  /** The owner blocked the viewer, from the viewer's relationship copy
   * (PST-REL-008). */
  blocked_by_owner: boolean;

  /** Set when `kind` is `quote`. The `owner` of a timeline target is the
   * permanent handle. */
  quote_target?: QuoteTarget;
}

/** The user who repeated the post an item shows (PST-RPT-013). */
model RepeatedBy {
  handle: Vetchium.Hub.HubHandle;
  repeated_at: utcDateTime;
}

model Post {
  ...EmbeddedPost;

  /** The viewer's own tenant holds a live Repeat of this post by the viewer
   * (PST-RPT-008). */
  viewer_repeated: boolean;

  /** Set on a Timeline or Posts-tab item that is a Repeat of this post
   * (PST-RPT-013). */
  repeated_by?: RepeatedBy;

  /** The target of a quote, read at response time (PST-QTE-009). Absent
   * when `kind` is `post`. */
  embed?: PostEmbed;

  /** Set only on the author's own read of a hidden post (MOD-PST-006). */
  moderation?: Vetchium.ModerationLabel;
}

model CreatePostRequest {
  body: PostBody;

  /** Default true. */
  allow_replies?: boolean;

  @maxItems(3)
  tags?: Vetchium.OpeningTagOID[];
}

model EditPostRequest {
  post_id: PostID;
  body: PostBody;

  /** The revision the caller read. A stale value is a conflict. */
  revision: int32;

  /** Absent or empty clears the tags. */
  @maxItems(3)
  tags?: Vetchium.OpeningTagOID[];
}

model RemovePostRequest {
  post_id: PostID;
}

model SetPostRepliesRequest {
  post_id: PostID;
  allow_replies: boolean;
}

model ListPostsRequest {
  owner: Vetchium.Hub.Profile.ProfileAddress;

  /** Lists only the owner's Articles, with no Repeats (ART-RD-006). */
  kind?: PostKind.Article;

  pagination_key?: Vetchium.PaginationKey;

  /** Default 20. */
  @minValue(1)
  @maxValue(50)
  limit?: int32;
}

model GetPostRequest {
  owner: Vetchium.Hub.Profile.ProfileAddress;
  post_id: PostID;
}

model ListPostsResponse {
  /** Live posts, newest first. Empty when `muted` is true. */
  posts: Post[];

  /** The caller muted the owner (PST-BLK-005). */
  muted: boolean;

  next_pagination_key?: Vetchium.PaginationKey;
}

alias PostErrors =
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.HubAuthenticationRequiredErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse;

alias PostResult = {
  @statusCode status_code: 200;
  @header("Cache-Control") cache_control: "no-store";
  @body body: Post;
};

alias NoContent = {
  @statusCode status_code: 204;
};

@route("/api/hub/posts")
@tag("Hub posts")
interface PostOperations {
  /**
   * Creates a top-level post. It needs Silver or higher. A repeat with the
   * same key replays the stored response.
   */
  @route("/create")
  @post
  @useAuth(BearerAuth)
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
    @body request: CreatePostRequest,
  ):
    | {
        @statusCode status_code: 201;
        @header("Cache-Control") cache_control: "no-store";
        @body body: Post;
      }
    | PostErrors
    | Vetchium.Problem.IdempotencyKeyConflictErrorResponse
    | Vetchium.Problem.HubPlanRequiredErrorResponse
    | Vetchium.Problem.HubPostLimitReachedErrorResponse
    | Vetchium.Problem.HubPostTagUnknownErrorResponse;

  /** Edits the words and tags for 30 minutes after creation. */
  @route("/edit")
  @post
  @useAuth(BearerAuth)
  edit(@body request: EditPostRequest):
    | PostResult
    | PostErrors
    | Vetchium.Problem.HubPostNotFoundErrorResponse
    | Vetchium.Problem.HubPostEditClosedErrorResponse
    | Vetchium.Problem.HubPostConflictErrorResponse
    | Vetchium.Problem.HubPlanRequiredErrorResponse
    | Vetchium.Problem.HubPostTagUnknownErrorResponse
    | Vetchium.Problem.HubContentHiddenErrorResponse;

  /** Clears the words and marks the post removed. */
  @route("/remove")
  @post
  @useAuth(BearerAuth)
  remove(@body request: RemovePostRequest):
    | NoContent
    | PostErrors
    | Vetchium.Problem.HubPostNotFoundErrorResponse;

  @route("/set-replies")
  @post
  @useAuth(BearerAuth)
  setReplies(@body request: SetPostRepliesRequest):
    | PostResult
    | PostErrors
    | Vetchium.Problem.HubPostNotFoundErrorResponse
    | Vetchium.Problem.HubContentHiddenErrorResponse;

  @route("/list")
  @post
  @useAuth(BearerAuth)
  list(@body request: ListPostsRequest):
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: ListPostsResponse;
      }
    | PostErrors
    | Vetchium.Problem.InvalidPaginationKeyErrorResponse
    | Vetchium.Problem.HubProfileNotFoundErrorResponse
    | Vetchium.Problem.HubPostUnavailableErrorResponse;

  @route("/get")
  @post
  @useAuth(BearerAuth)
  get(@body request: GetPostRequest):
    | PostResult
    | PostErrors
    | Vetchium.Problem.HubPostNotFoundErrorResponse
    | Vetchium.Problem.HubPostUnavailableErrorResponse;
}
