import "@typespec/http";
import "@typespec/openapi";

import "../../common/authentication.tsp";
import "../../common/idempotency.tsp";
import "../../common/pagination.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/hub/authentication.tsp";
import "../../problem/hub/follows.tsp";
import "../../problem/hub/profile.tsp";
import "../operations/operations.tsp";
import "../profile/public.tsp";
import "../types.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub.Follows;

/** Names one other Hub user by handle or active alias. */
model FollowUserRequest {
  user: Vetchium.Hub.Profile.ProfileAddress;
}

/** `pending` while the followed user's region has not answered yet. */
enum FollowState {
  Pending: "pending",
  Following: "following",
}

model FollowedUser {
  handle: Vetchium.Hub.HubHandle;
  state: FollowState;
  followed_at: utcDateTime;
}

model ListFollowingRequest {
  pagination_key?: Vetchium.PaginationKey;

  /** Default 20. */
  @minValue(1)
  @maxValue(50)
  limit?: int32;
}

model ListFollowingResponse {
  /** Newest first. Only the caller reads this list. */
  users: FollowedUser[];

  /** Users in `pending` or `following`, not only this page. */
  following_count: int32;

  next_pagination_key?: Vetchium.PaginationKey;
}

alias FollowErrors =
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.HubAuthenticationRequiredErrorResponse
  | Vetchium.Problem.HubProfileNotFoundErrorResponse
  | Vetchium.Problem.HubProfileUnavailableErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse;

@route("/api/hub/follows")
@tag("Hub follows")
interface FollowOperations {
  /**
   * Follows a user. A repeat follow of a user already followed or pending
   * changes nothing. It returns `202` while the command to the followed
   * user's tenant is pending.
   */
  @route("/follow")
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
  follow(
    @header("Idempotency-Key") idempotency_key: Vetchium.IdempotencyKey,
    @body request: FollowUserRequest,
  ):
    | {
        @statusCode status_code: 204;
        @header("Cache-Control") cache_control: "no-store";
      }
    | {
        @statusCode status_code: 202;
        @header("Cache-Control") cache_control: "no-store";
        @body body: Vetchium.Hub.Operations.PendingOperation;
      }
    | FollowErrors
    | Vetchium.Problem.IdempotencyKeyConflictErrorResponse
    | Vetchium.Problem.HubFollowRefusedErrorResponse
    | Vetchium.Problem.HubFollowBlockedByYouErrorResponse
    | Vetchium.Problem.HubFollowConflictErrorResponse
    | Vetchium.Problem.HubFollowLimitReachedErrorResponse
    | Vetchium.Problem.HubFollowUnavailableErrorResponse;

  /** Ends the caller's follow. A repeat call changes nothing. */
  @route("/unfollow")
  @post
  @useAuth(BearerAuth)
  unfollow(@body request: FollowUserRequest):
    | {
        @statusCode status_code: 204;
        @header("Cache-Control") cache_control: "no-store";
      }
    | FollowErrors;

  @route("/list")
  @post
  @useAuth(BearerAuth)
  list(@body request: ListFollowingRequest):
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: ListFollowingResponse;
      }
    | Vetchium.Problem.InvalidJSONErrorResponse
    | Vetchium.Problem.ValidationFailedErrorResponse
    | Vetchium.Problem.HubAuthenticationRequiredErrorResponse
    | Vetchium.Problem.InvalidPaginationKeyErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;
}
