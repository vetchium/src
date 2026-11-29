import "@typespec/http";

import "../../common/pagination.tsp";
import "../../problem/common.tsp";
import "../../problem/hub/posts.tsp";
import "./posts.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub.Posts;

model ListTimelineRequest {
  pagination_key?: Vetchium.PaginationKey;

  /** Default 20. */
  @minValue(1)
  @maxValue(50)
  limit?: int32;
}

model ListTimelineResponse {
  /**
   * The caller's own live posts and quotes and those of the users the caller
   * follows, newest first. A page can be short: posts that were removed or
   * live in a region that did not answer are left out, so the list ends only
   * when `next_pagination_key` is absent (PST-TL-006).
   */
  posts: Post[];

  /** Users in `pending` or `following`. */
  following_count: int32;

  next_pagination_key?: Vetchium.PaginationKey;
}

@route("/api/hub/timeline")
@tag("Hub timeline")
interface TimelineOperations {
  @route("/list")
  @post
  @useAuth(BearerAuth)
  list(@body request: ListTimelineRequest):
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: ListTimelineResponse;
      }
    | PostErrors
    | Vetchium.Problem.InvalidPaginationKeyErrorResponse;
}
