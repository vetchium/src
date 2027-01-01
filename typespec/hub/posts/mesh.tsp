import "@typespec/http";

import "../../common/authentication.tsp";
import "../../common/pagination.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/global-coordinator/authentication.tsp";
import "../../problem/hub/posts.tsp";
import "../../problem/hub/profile.tsp";
import "../../directory/directory.tsp";
import "../types.tsp";
import "./posts.tsp";
import "./quotes.tsp";
import "./repeats.tsp";
import "./replies.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub.Posts;

/** A post as the owner's tenant serves it to another tenant. It has no
 * `blocked_by_owner`, `viewer_repeated`, or `repeated_by`: the viewer's
 * hub-api adds them (PST-REL-008, PST-RPT-008, PST-RPT-013). */
model MeshPost {
  ...OmitProperties<
    Post,
    "blocked_by_owner" | "viewer_repeated" | "repeated_by"
  >;
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
}

/** The viewer fields come from the local Hub API session. The serving tenant
 * verifies that the calling tenant homes the viewer (PST-RD-003). */
model MeshListPostsRequest {
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;

  /** As `kind` of `list` (ART-RD-006). */
  kind?: PostKind.Article;

  pagination_key?: Vetchium.PaginationKey;

  /** Default 20. */
  @minValue(1)
  @maxValue(50)
  limit?: int32;
}

/** A Repeat in the repeater's tenant. It holds no words: it names the
 * original, which the viewer's hub-api reads from the original's tenant
 * (PST-RPT-014). */
model MeshRepeatItem {
  repeat_post_id: PostID;
  created_at: utcDateTime;
  original_owner_hub_user_did: Vetchium.Hub.HubUserDID;
  original_owner_handle: Vetchium.Hub.HubHandle;
  original_owner_country_shard_id: Vetchium.Directory.CountryShardID;
  original_post_id: PostID;
}

model MeshPostListItemPost {
  type: "post";
  post: MeshPost;
}

model MeshPostListItemRepeat {
  type: "repeat";
  repeat: MeshRepeatItem;
}

/** Discriminated on `type`. */
alias MeshPostListItem = MeshPostListItemPost | MeshPostListItemRepeat;

model MeshListPostsResponse {
  /** The owner's permanent handle, which a Repeat's `repeated_by` names when
   * the viewer reached the owner by an alias (PST-RPT-014). */
  owner_handle: Vetchium.Hub.HubHandle;

  /** Live posts, quotes, and Repeats, newest first (PST-RPT-014). */
  items: MeshPostListItem[];

  next_pagination_key?: Vetchium.PaginationKey;
}

model MeshPostReference {
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  post_id: PostID;
}

model MeshGetManyPostsRequest {
  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;

  @minItems(1)
  @maxItems(50)
  posts: MeshPostReference[];
}

model MeshPostFound {
  status: "found";
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  post_id: PostID;
  post: MeshPost;
}

model MeshPostNotFound {
  status: "not-found";
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  post_id: PostID;
}

/** The serving tenant does not home the owner. */
model MeshPostNotHomed {
  status: "not-homed";
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  post_id: PostID;
}

/** The relay could not read the owner's region in time. Only the posts of
 * that owner are unavailable. Peer tenants never answer this status. */
model MeshPostUnavailable {
  status: "unavailable";
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  post_id: PostID;
}

alias MeshPostResult =
  | MeshPostFound
  | MeshPostNotFound
  | MeshPostNotHomed
  | MeshPostUnavailable;

model MeshGetManyPostsResponse {
  /** One result for each requested reference, in request order. */
  results: MeshPostResult[];
}

/** A reply as the post owner's tenant serves it, without
 * `blocked_by_author`. The author DID lets the
 * viewer's tenant filter muted authors (PST-THR-005). */
model MeshReply {
  ...OmitProperties<Reply, "blocked_by_author" | "sub_replies">;
  author_hub_user_did: Vetchium.Hub.HubUserDID;

  /** The first sub-replies of a top-level reply (PST-THR-013). */
  sub_replies?: MeshReply[];
}

model MeshListRepliesRequest {
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  post_id: PostID;
  parent_reply_id?: PostID;

  /** Starts the page at this reply (PST-THR-009). Not with `pagination_key`. */
  from_reply_id?: PostID;

  /** Lists newest first, not with `from_reply_id` (PST-THR-011). */
  newest_first?: boolean;

  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;
  pagination_key?: Vetchium.PaginationKey;

  /** Default 20. */
  @minValue(1)
  @maxValue(50)
  limit?: int32;

  /** As `sub_reply_limit` of `list-replies` (PST-THR-013). */
  @minValue(0)
  @maxValue(3)
  sub_reply_limit?: int32;
}

model MeshListRepliesResponse {
  /** Oldest first, or newest first when the request asks. */
  replies: MeshReply[];

  next_pagination_key?: Vetchium.PaginationKey;
}

model MeshGetReplyRequest {
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  post_id: PostID;
  reply_id: PostID;
  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;
}

/** What the replier's tenant needs before a sub-reply (PST-RPL-004). It holds
 * no words. */
model MeshGetReplyResponse {
  reply_id: PostID;
  post_id: PostID;
  parent_reply_id?: PostID;
  author_hub_user_did: Vetchium.Hub.HubUserDID;
  author_country_shard_id: Vetchium.Directory.CountryShardID;
  author_handle: Vetchium.Hub.HubHandle;
  state: ThreadReplyState;
}

model MeshListAuthorRepliesRequest {
  author_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;
  pagination_key?: Vetchium.PaginationKey;

  /** Default 20. */
  @minValue(1)
  @maxValue(50)
  limit?: int32;
}

model MeshListAuthorRepliesResponse {
  /** Newest first. */
  replies: AuthorReply[];

  next_pagination_key?: Vetchium.PaginationKey;
}

/**
 * The quoter's tenant asks the owner's tenant whether a timeline post can be
 * quoted (PST-QTE-003). The viewer is the quoter.
 */
model MeshReadQuoteTargetRequest {
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  target_post_id: PostID;
  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;
}

model MeshEmbedReference {
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  target_post_id: PostID;
  quote_post_id: PostID;
  quoter_hub_user_did: Vetchium.Hub.HubUserDID;
}

/** An embed read, batched by region (PST-QTE-009). */
model MeshReadEmbedsRequest {
  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;

  @minItems(1)
  @maxItems(50)
  items: MeshEmbedReference[];
}

model MeshEmbedFound {
  status: "post";
  target_post_id: PostID;
  quote_post_id: PostID;
  post: MeshPost;
}

/** A removed, missing, or unpublished target. */
model MeshEmbedUnavailable {
  status: "unavailable";
  target_post_id: PostID;
  quote_post_id: PostID;
}

alias MeshEmbedResult = MeshEmbedFound | MeshEmbedUnavailable;

model MeshReadEmbedsResponse {
  /** One result for each item, in request order. */
  results: MeshEmbedResult[];
}

model MeshListQuotesRequest {
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  post_id: PostID;
  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;
  pagination_key?: Vetchium.PaginationKey;

  /** Default 20. */
  @minValue(1)
  @maxValue(50)
  limit?: int32;
}

/** Where to read one quote post. It holds no words. */
model MeshQuoteReference {
  quoter_hub_user_did: Vetchium.Hub.HubUserDID;
  quoter_handle: Vetchium.Hub.HubHandle;
  quoter_country_shard_id: Vetchium.Directory.CountryShardID;
  quote_post_id: PostID;
  created_at: utcDateTime;
}

model MeshListQuotesResponse {
  /** Newest first. */
  quotes: MeshQuoteReference[];

  next_pagination_key?: Vetchium.PaginationKey;
}

alias MeshErrors =
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.HubProfileNotFoundErrorResponse
  | Vetchium.Problem.HubProfileUnavailableErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse;

// The relay answers an unreachable region per item, so a get-many or embeds
// read through it never fails with `503`.
alias MeshRelayItemErrors =
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.HubProfileNotFoundErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse;

alias MeshReplyErrors =
  | MeshErrors
  | Vetchium.Problem.HubPostNotFoundErrorResponse
  | Vetchium.Problem.HubReplyNotFoundErrorResponse;

alias MeshListPostsResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshListPostsResponse;
    }
  | Vetchium.Problem.InvalidPaginationKeyErrorResponse
  | MeshErrors;

alias MeshGetManyPostsResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshGetManyPostsResponse;
    }
  | MeshErrors;

alias MeshListRepliesResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshListRepliesResponse;
    }
  | Vetchium.Problem.InvalidPaginationKeyErrorResponse
  | MeshReplyErrors;

alias MeshGetReplyResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshGetReplyResponse;
    }
  | MeshReplyErrors;

alias MeshReadQuoteTargetResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshPost;
    }
  | MeshErrors
  | Vetchium.Problem.HubPostNotFoundErrorResponse
  | Vetchium.Problem.HubPostQuoteRefusedErrorResponse;

alias MeshRelayGetManyPostsResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshGetManyPostsResponse;
    }
  | MeshRelayItemErrors;

alias MeshRelayReadEmbedsResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshReadEmbedsResponse;
    }
  | MeshRelayItemErrors;

alias MeshReadEmbedsResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshReadEmbedsResponse;
    }
  | MeshErrors;

alias MeshListQuotesResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshListQuotesResponse;
    }
  | Vetchium.Problem.InvalidPaginationKeyErrorResponse
  | MeshErrors
  | Vetchium.Problem.HubPostNotFoundErrorResponse;

alias MeshListAuthorRepliesResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshListAuthorRepliesResponse;
    }
  | Vetchium.Problem.InvalidPaginationKeyErrorResponse
  | MeshErrors;

@route("/mesh/posts")
@tag("Tenant-local post relay")
@useAuth(BearerAuth)
interface PostRelayOperations {
  @route("/list")
  @post
  list(@body request: MeshListPostsRequest):
    | MeshListPostsResult
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;

  @route("/get-many")
  @post
  getMany(@body request: MeshGetManyPostsRequest):
    | MeshRelayGetManyPostsResult
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;

  @route("/list-replies")
  @post
  listReplies(@body request: MeshListRepliesRequest):
    | MeshListRepliesResult
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;

  @route("/get-reply")
  @post
  getReply(@body request: MeshGetReplyRequest):
    | MeshGetReplyResult
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;

  @route("/list-author-replies")
  @post
  listAuthorReplies(@body request: MeshListAuthorRepliesRequest):
    | MeshListAuthorRepliesResult
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;

  @route("/read-quote-target")
  @post
  readQuoteTarget(@body request: MeshReadQuoteTargetRequest):
    | MeshReadQuoteTargetResult
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;

  @route("/read-embeds")
  @post
  readEmbeds(@body request: MeshReadEmbedsRequest):
    | MeshRelayReadEmbedsResult
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;

  @route("/list-quotes")
  @post
  listQuotes(@body request: MeshListQuotesRequest):
    | MeshListQuotesResult
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;
}

@route("/api/mesh/posts")
@tag("Authenticated peer post read")
@useAuth(Vetchium.Authentication.MutualTLSAuth)
interface PostPeerOperations {
  @route("/list")
  @post
  list(@body request: MeshListPostsRequest): MeshListPostsResult;

  @route("/get-many")
  @post
  getMany(@body request: MeshGetManyPostsRequest): MeshGetManyPostsResult;

  @route("/list-replies")
  @post
  listReplies(@body request: MeshListRepliesRequest): MeshListRepliesResult;

  @route("/get-reply")
  @post
  getReply(@body request: MeshGetReplyRequest): MeshGetReplyResult;

  @route("/list-author-replies")
  @post
  listAuthorReplies(
    @body request: MeshListAuthorRepliesRequest,
  ): MeshListAuthorRepliesResult;

  @route("/read-quote-target")
  @post
  readQuoteTarget(
    @body request: MeshReadQuoteTargetRequest,
  ): MeshReadQuoteTargetResult;

  @route("/read-embeds")
  @post
  readEmbeds(@body request: MeshReadEmbedsRequest): MeshReadEmbedsResult;

  @route("/list-quotes")
  @post
  listQuotes(@body request: MeshListQuotesRequest): MeshListQuotesResult;
}
