import "@typespec/http";

import "../../common/authentication.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/hub/authentication.tsp";
import "../../problem/hub/posts.tsp";
import "../profile/public.tsp";
import "../types.tsp";
import "./posts.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub.Posts;

/** Repeats a live post or quote post. The `owner` may be an alias
 * (PST-OWN-004). */
model RepeatPostRequest {
  owner: Vetchium.Hub.Profile.ProfileAddress;
  post_id: PostID;
}

model RepeatPostResponse {
  /** The ID of the Repeat row in the repeater's tenant (PST-RPT-004). */
  repeat_post_id: PostID;
}

model UndoRepeatRequest {
  /** The ID of the original post (PST-RPT-005). */
  post_id: PostID;
}

@route("/api/hub/posts")
@tag("Hub posts")
interface RepeatOperations {
  /**
   * Repeats a post to the caller's followers. Every tier may repeat. A
   * repeat of a post the caller already repeats answers `200` with the
   * existing ID. A repeat with the same key replays the stored response.
   */
  @route("/repeat")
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
  repeat(
    @header("Idempotency-Key") idempotency_key: Vetchium.IdempotencyKey,
    @body request: RepeatPostRequest,
  ):
    | {
        @statusCode status_code: 201;
        @header("Cache-Control") cache_control: "no-store";
        @body body: RepeatPostResponse;
      }
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: RepeatPostResponse;
      }
    | PostErrors
    | Vetchium.Problem.IdempotencyKeyConflictErrorResponse
    | Vetchium.Problem.HubPostNotFoundErrorResponse
    | Vetchium.Problem.HubPostRepeatRefusedErrorResponse
    | Vetchium.Problem.HubPostUnavailableErrorResponse
    | Vetchium.Problem.HubPostLimitReachedErrorResponse;

  /** Removes the caller's live Repeat. Without one it is a no-op. */
  @route("/undo-repeat")
  @post
  @useAuth(BearerAuth)
  undoRepeat(@body request: UndoRepeatRequest): NoContent | PostErrors;
}
