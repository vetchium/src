import "../common/moderation.tsp";
import "../directory/directory.tsp";
import "../hub/moderation/moderation.tsp";
import "../hub/posts/posts.tsp";
import "../hub/types.tsp";
import "../problem/federation/commands.tsp";
import "../problem/hub/moderation.tsp";

namespace Vetchium.Federation.Moderation;

/**
 * The payload of the `hub-report-submit` command. Its initiator is the
 * reporter's home tenant and its authority principal is the Hub user or Org
 * that owns the target; for a reply, the reply's author (MOD-REP-006).
 */
model HubReportSubmitPayload {
  target: Vetchium.Hub.Moderation.ReportTarget;
  reason_code: Vetchium.ModerationReportReasonCode;
  note?: Vetchium.ModerationReportNote;
  reporter_hub_user_did: Vetchium.Hub.HubUserDID;
  reporter_handle: Vetchium.Hub.HubHandle;
}

/** The stored `200` result of `hub-report-submit`. It tells nothing. */
model HubReportSubmitResult {}

/** The deterministic rejections of `hub-report-submit` (MOD-REP-007). */
alias HubReportSubmitRejections =
  | Vetchium.Problem.HubReportTargetNotFoundErrorResponse
  | Vetchium.Problem.FederationInitiatorMismatchErrorResponse;

/**
 * The payload of the `hub-reply-moderated` event. Its origin is the reply
 * author's tenant; the destination is the post owner. Aggregate type
 * `hub_reply`, aggregate id the reply ID, version the reply's `version`. It
 * shares a watermark with `hub-reply-edited` (MOD-PST-004).
 */
model HubReplyModeratedPayload {
  post_id: Vetchium.Hub.Posts.PostID;
  reply_id: Vetchium.Hub.Posts.PostID;

  /** True when an administrator hid the reply, false when restored it. */
  hidden: boolean;

  /** The origin: the reply author, whom the sending tenant must home. */
  author_hub_user_did: Vetchium.Hub.HubUserDID;
}

/**
 * The payload of the `hub-account-moderated` event. Its origin is the user's
 * home tenant; one event goes to every `country_shard` number. Aggregate type
 * `hub_account_moderation`, aggregate id the user's DID, and a version that
 * only grows (MOD-USR-004).
 */
model HubAccountModeratedPayload {
  hub_user_did: Vetchium.Hub.HubUserDID;
  handle: Vetchium.Hub.HubHandle;

  /** The user's number. */
  country_shard_id: Vetchium.Directory.CountryShardID;

  suspended: boolean;
}
