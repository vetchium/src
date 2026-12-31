import "@typespec/http";

import "../../common/authentication.tsp";
import "../../common/localization.tsp";
import "../../common/pagination.tsp";
import "../../directory/directory.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/global-coordinator/authentication.tsp";
import "../../problem/hub/authentication.tsp";
import "../../problem/hub/follows.tsp";
import "../../problem/hub/profile.tsp";
import "../blocks/blocks.tsp";
import "../types.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub.Follows;

/** Finds Hub users in one region (PST-SRC-001). */
model SearchUsersRequest {
  /** A tenant in the country table. */
  region: Vetchium.Directory.TenantID;

  /** 2 to 64 Unicode code points after trimming, without U+0000. */
  @minLength(2)
  @maxLength(64)
  query: string;

  /** Default 20. */
  @minValue(1)
  @maxValue(50)
  limit?: int32;

  /**
   * Opaque. It encodes a `UserSearchPosition`; no other user's DID reaches
   * the browser.
   */
  pagination_key?: Vetchium.PaginationKey;
}

/** One match. No DID reaches the browser (PST-SRC-006). */
model SearchedUser {
  handle: Vetchium.Hub.HubHandle;
  `alias`?: Vetchium.Directory.HubAlias;
  display_name: Vetchium.DisplayName;
  picture_url?: url;

  /** The viewer's relationship, read from the viewer's own tenant. */
  relationship: Vetchium.Hub.Blocks.RelationshipState;
}

model SearchUsersResponse {
  /** Prefix matches first, then by lowercased display name, then handle. */
  users: SearchedUser[];

  next_pagination_key?: Vetchium.PaginationKey;
}

/**
 * Where the next page resumes: after this prefix rank (0 when a display name,
 * handle, or active alias starts with the query, else 1), lowercased display
 * name, then handle.
 */
model UserSearchPosition {
  @minValue(0)
  @maxValue(1)
  prefix_rank: int32;

  @minLength(1)
  @maxLength(400)
  sort_name: string;

  handle: Vetchium.Hub.HubHandle;
}

/** The peer receiver verifies that the caller tenant homes the viewer's DID;
 * it does not check the handle (PST-RD-003). */
model PeerSearchUsersRequest {
  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;

  @minLength(2)
  @maxLength(64)
  query: string;

  @minValue(1)
  @maxValue(50)
  limit: int32;

  after?: UserSearchPosition;
}

/** Carries the DID so hub-api can join the viewer's relationship rows. */
model PeerSearchedUser {
  hub_user_did: Vetchium.Hub.HubUserDID;
  handle: Vetchium.Hub.HubHandle;
  `alias`?: Vetchium.Directory.HubAlias;
  display_name: Vetchium.DisplayName;
  picture_url?: url;
  position: UserSearchPosition;
}

model PeerSearchUsersResponse {
  users: PeerSearchedUser[];

  /** Whether the tenant holds more matches after the last one returned. */
  has_more: boolean;
}

/** Sent only by the local Hub API after authenticating the viewer. */
model RelaySearchUsersRequest {
  tenant: Vetchium.Directory.TenantID;
  search: PeerSearchUsersRequest;
}

alias SearchUsersErrors =
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.InvalidPaginationKeyErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse;

// The relay and peer take the position as `after`, not a key, so they never
// answer `invalid-pagination-key`; both verify the viewer first.
alias PeerSearchUsersErrors =
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse
  | Vetchium.Problem.HubProfileNotFoundErrorResponse;

@route("/api/hub/users")
@tag("Hub user search")
interface UserSearchOperations {
  @route("/search")
  @post
  @useAuth(BearerAuth)
  search(@body request: SearchUsersRequest):
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: SearchUsersResponse;
      }
    | SearchUsersErrors
    | Vetchium.Problem.HubAuthenticationRequiredErrorResponse
    | Vetchium.Problem.HubUserSearchUnavailableErrorResponse;
}

@route("/mesh/users")
@tag("Tenant-local user search relay")
@useAuth(BearerAuth)
interface UserSearchRelayOperations {
  @route("/search")
  @post
  search(@body request: RelaySearchUsersRequest):
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: PeerSearchUsersResponse;
      }
    | PeerSearchUsersErrors
    | Vetchium.Problem.HubUserSearchUnavailableErrorResponse
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;
}

// A caller without a tenant certificate fails the handshake; one whose
// certificate names no tenant homes no viewer, so it gets `404`.
@route("/api/mesh/users")
@tag("Authenticated peer user search")
@useAuth(Vetchium.Authentication.MutualTLSAuth)
interface UserSearchPeerOperations {
  @route("/search")
  @post
  search(@body request: PeerSearchUsersRequest):
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: PeerSearchUsersResponse;
      }
    | PeerSearchUsersErrors
    | Vetchium.Problem.HubProfileUnavailableErrorResponse;
}
