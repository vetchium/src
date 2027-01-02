import "@typespec/http";
import "@typespec/openapi";

import "../../common/authentication.tsp";
import "../../common/idempotency.tsp";
import "../../common/moderation.tsp";
import "../../orgs/types.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/hub/authentication.tsp";
import "../../problem/hub/moderation.tsp";
import "../openings/public.tsp";
import "../posts/posts.tsp";
import "../profile/public.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub.Moderation;

/** A post or quote post, by its owner's address. */
model PostReportTarget {
  type: Vetchium.ModerationTargetType.Post;
  owner: Vetchium.Hub.Profile.ProfileAddress;
  post_id: Vetchium.Hub.Posts.PostID;
}

/** A published Article, by its author's address and post ID. */
model ArticleReportTarget {
  type: Vetchium.ModerationTargetType.Article;
  owner: Vetchium.Hub.Profile.ProfileAddress;
  post_id: Vetchium.Hub.Posts.PostID;
}

/** A reply. `owner` is the owner of the post it is on. */
model ReplyReportTarget {
  type: Vetchium.ModerationTargetType.Reply;
  owner: Vetchium.Hub.Profile.ProfileAddress;
  post_id: Vetchium.Hub.Posts.PostID;
  reply_id: Vetchium.Hub.Posts.PostID;
}

model OpeningReportTarget {
  type: Vetchium.ModerationTargetType.Opening;
  domain: Vetchium.Orgs.OrgDomain;
  opening_number: Vetchium.Hub.Openings.OpeningNumber;
}

model HubUserReportTarget {
  type: Vetchium.ModerationTargetType.HubUser;
  address: Vetchium.Hub.Profile.ProfileAddress;
}

model OrgReportTarget {
  type: Vetchium.ModerationTargetType.Org;
  domain: Vetchium.Orgs.OrgDomain;
}

/** The browser address of the reported item (MOD-REP-002). */
@discriminated(#{ envelope: "none", discriminatorPropertyName: "type" })
union ReportTarget {
  post: PostReportTarget,
  reply: ReplyReportTarget,
  article: ArticleReportTarget,
  opening: OpeningReportTarget,
  hub_user: HubUserReportTarget,
  org: OrgReportTarget,
}

model ReportRequest {
  target: ReportTarget;
  reason_code: Vetchium.ModerationReportReasonCode;

  /** Required with `V901` (MOD-RSN-003). */
  note?: Vetchium.ModerationReportNote;
}

@route("/api/hub/moderation")
@tag("Hub moderation")
interface ReportOperations {
  /**
   * Reports an item or an account the caller can read to its home tenant
   * (MOD-REP-001). It answers `202` also while the command to that tenant is
   * pending, and for a report that already is open (MOD-REP-008). It never
   * tells the reporter the outcome.
   */
  @route("/report")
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
  report(
    @header("Idempotency-Key") idempotency_key: Vetchium.IdempotencyKey,
    @body request: ReportRequest,
  ):
    | {
        @statusCode status_code: 202;
        @header("Cache-Control") cache_control: "no-store";
      }
    | Vetchium.Problem.InvalidJSONErrorResponse
    | Vetchium.Problem.ValidationFailedErrorResponse
    | Vetchium.Problem.HubAuthenticationRequiredErrorResponse
    | Vetchium.Problem.HubReportTargetNotFoundErrorResponse
    | Vetchium.Problem.HubReportOwnTargetErrorResponse
    | Vetchium.Problem.HubReportLimitReachedErrorResponse
    | Vetchium.Problem.HubReportUnavailableErrorResponse
    | Vetchium.Problem.IdempotencyKeyConflictErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;
}
