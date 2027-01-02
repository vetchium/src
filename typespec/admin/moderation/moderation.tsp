import "@typespec/http";
import "@typespec/openapi";

import "../../common/authentication.tsp";
import "../../common/common.tsp";
import "../../common/moderation.tsp";
import "../../common/opening_tags.tsp";
import "../../common/openings.tsp";
import "../../common/pagination.tsp";
import "../../hub/posts/article_card.tsp";
import "../../hub/types.tsp";
import "../../orgs/types.tsp";
import "../../problem/admin/authentication.tsp";
import "../../problem/admin/authorization.tsp";
import "../../problem/admin/moderation.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";

using TypeSpec.Http;

namespace Vetchium.Admin.Moderation;

@format("uuid")
scalar ModerationCaseID extends string;

/** What the reference field takes (MOD-CAS-006), trimmed. */
@minLength(1)
@maxLength(2048)
scalar ModerationReference extends string;

/** A case is open while it has an open report (MOD-CAS-002). */
enum ModerationCaseState {
  Open: "open",
  Closed: "closed",
}

/** What the target is now. Accounts are `visible` or `suspended`. */
enum ModerationStatus {
  Visible: "visible",
  Hidden: "hidden",
  Deleted: "deleted",
  Suspended: "suspended",
}

/** What an administrator can do to a case, and what a decision did. */
enum ModerationAction {
  DismissReports: "dismiss_reports",
  Hide: "hide",
  Restore: "restore",
  Delete: "delete",
  Suspend: "suspend",
  Reinstate: "reinstate",
}

enum ModerationReportState {
  Open: "open",
  Dismissed: "dismissed",
  Actioned: "actioned",
}

/** The lifecycle state of a reported account. `suspended` is an Org with a
 * lost domain; `admin_suspended` and `disabled` are suspensions. */
enum CaseAccountState {
  Active: "active",
  Disabled: "disabled",
  Suspended: "suspended",
  AdminSuspended: "admin_suspended",
}

/** Enough of the target for a list row. */
model CaseTarget {
  /** The owner's handle, absent for an Org or an Opening. */
  handle?: Vetchium.Hub.HubHandle;

  /** The Org's domain, for an Org or an Opening. */
  domain?: Vetchium.Orgs.OrgDomain;

  /** An Article's or an Opening's title. */
  title?: string;

  /** The first part of a post's or a reply's words. */
  excerpt?: string;
}

model ModerationCase {
  case_id: ModerationCaseID;

  /** Every decision sends back the one it read (MOD-GEN-005). */
  @minValue(1)
  version: int32;

  state: ModerationCaseState;
  status: ModerationStatus;
  target_type: Vetchium.ModerationTargetType;
  target: CaseTarget;
  open_reports: int32;
  total_reports: int32;

  /** The distinct codes of its reports and decisions. */
  reason_codes: Vetchium.ModerationReasonCode[];

  created_at: utcDateTime;
  last_activity_at: utcDateTime;
}

/** The words of reported content as they are now (MOD-CAS-004). */
model CaseContent {
  /** The author removed the content, so there are no words. */
  words_removed: boolean;

  /** An Article's title. */
  title?: string;

  /** A post's or a reply's words, or an Article's Markdown. */
  body?: string;

  tags?: Vetchium.OpeningTagOID[];

  /** An Article's signed images; empty for other content. */
  images: Vetchium.Hub.Posts.ArticleImage[];

  /** An Opening's content. */
  opening?: Vetchium.OpeningContent;

  created_at?: utcDateTime;
}

/** The card, state, and plan of a reported account. */
model CaseAccount {
  /** A Hub user's handle. */
  handle?: Vetchium.Hub.HubHandle;

  /** An Org's domain. */
  domain?: Vetchium.Orgs.OrgDomain;

  display_name: Vetchium.DisplayName;

  /** A signed Hub user picture or Org logo. */
  picture_url?: url;

  state: CaseAccountState;

  /** The plan's OID. */
  plan: string;
}

model ModerationDecision {
  /** A UUID. */
  decision_id: string;

  action: ModerationAction;

  /** Absent for a dismissal and for a reversal. */
  reason_code?: Vetchium.ModerationReasonCode;

  author_text?: Vetchium.ModerationAuthorText;
  internal_note?: Vetchium.ModerationInternalNote;
  notify: boolean;
  decided_by_email: Vetchium.EmailAddress;
  decided_at: utcDateTime;
}

model ModerationReport {
  /** A UUID. */
  report_id: string;

  reason_code: Vetchium.ModerationReasonCode;
  note?: Vetchium.ModerationReportNote;

  /** Only administrators who read reports see it (MOD-REP-009). */
  reporter_handle: Vetchium.Hub.HubHandle;

  state: ModerationReportState;
  created_at: utcDateTime;
}

model ListModerationCasesRequest {
  state?: ModerationCaseState;
  target_type?: Vetchium.ModerationTargetType;

  /** A case with a report or a decision of this code. */
  reason_code?: Vetchium.ModerationReasonCode;

  status?: ModerationStatus;

  @minValue(1)
  @maxValue(50)
  limit?: int32 = 20;

  pagination_key?: Vetchium.PaginationKey;
}

model ListModerationCasesResponse {
  /** Newest activity first. */
  cases: ModerationCase[];

  next_pagination_key?: Vetchium.PaginationKey;
}

model CountModerationCasesRequest {}

/** The open cases, by target type and in total (MOD-CAS-003). */
model CountModerationCasesResponse {
  total: int32;
  post: int32;
  reply: int32;
  article: int32;
  opening: int32;
  hub_user: int32;
  org: int32;
}

model GetModerationCaseRequest {
  case_id: ModerationCaseID;

  /** The page size of `reports`. */
  @minValue(1)
  @maxValue(50)
  limit?: int32 = 20;

  pagination_key?: Vetchium.PaginationKey;
}

model GetModerationCaseResponse {
  ...ModerationCase;

  /** Present for content. */
  content?: CaseContent;

  /** Present for an account. */
  account?: CaseAccount;

  /** Every decision, newest first. */
  decisions: ModerationDecision[];

  /** One page, newest first. */
  reports: ModerationReport[];

  /** What the state allows and the caller's permissions grant (MOD-CAS-005). */
  allowed_actions: ModerationAction[];

  next_pagination_key?: Vetchium.PaginationKey;
}

model OpenModerationCaseRequest {
  /** A Hub URL of the item, a handle or active alias, or an Org domain. */
  reference: ModerationReference;
}

model DismissModerationReportsRequest {
  case_id: ModerationCaseID;

  @minValue(1)
  version: int32;

  internal_note?: Vetchium.ModerationInternalNote;
}

/** For `hide-content`, `delete-content`, and `suspend-account`. */
model ModerationDecisionRequest {
  case_id: ModerationCaseID;

  @minValue(1)
  version: int32;

  reason_code: Vetchium.ModerationDecisionReasonCode;

  /** Required with `V901` (MOD-RSN-003). */
  author_text?: Vetchium.ModerationAuthorText;

  internal_note?: Vetchium.ModerationInternalNote;

  /** Sends the author one email (MOD-DEC-003). */
  notify?: boolean = false;
}

/** For `restore-content` and `reinstate-account`. */
model ModerationReversalRequest {
  case_id: ModerationCaseID;

  @minValue(1)
  version: int32;

  internal_note?: Vetchium.ModerationInternalNote;
  notify?: boolean = false;
}

alias ModerationErrors =
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.AdminAuthenticationRequiredErrorResponse
  | Vetchium.Problem.AdminPermissionRequiredErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse;

alias CaseWriteErrors =
  | ModerationErrors
  | Vetchium.Problem.ModerationCaseNotFoundErrorResponse
  | Vetchium.Problem.ModerationCaseVersionConflictErrorResponse
  | Vetchium.Problem.ModerationStateConflictErrorResponse;

alias OK<T> = {
  @statusCode status_code: 200;
  @header("Cache-Control") cache_control: "no-store";
  @body body: T;
};

alias Done = {
  @statusCode status_code: 204;
  @header("Cache-Control") cache_control: "no-store";
};

@route("/api/admin")
@tag("Admin moderation")
interface Operations {
  @route("/list-moderation-cases")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-permission",
    "admin:view_moderation"
  )
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-pagination-consistency",
    "live-best-effort"
  )
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-pagination-key-binds",
    #["normalized-filters", "last_activity_at", "case_id"]
  )
  listCases(@body request: ListModerationCasesRequest):
    | OK<ListModerationCasesResponse>
    | ModerationErrors
    | Vetchium.Problem.InvalidPaginationKeyErrorResponse;

  @route("/count-moderation-cases")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-permission",
    "admin:view_moderation"
  )
  countCases(@body request: CountModerationCasesRequest):
    | OK<CountModerationCasesResponse>
    | ModerationErrors;

  @route("/get-moderation-case")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-permission",
    "admin:view_moderation"
  )
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-pagination-consistency",
    "live-best-effort"
  )
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-pagination-key-binds",
    #["case_id", "created_at", "report_id"]
  )
  getCase(@body request: GetModerationCaseRequest):
    | OK<GetModerationCaseResponse>
    | ModerationErrors
    | Vetchium.Problem.ModerationCaseNotFoundErrorResponse
    | Vetchium.Problem.InvalidPaginationKeyErrorResponse;

  /** Finds the case of an item or account, and creates one without reports
   * when none exists (MOD-CAS-006). */
  @route("/open-moderation-case")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-any-permission",
    #["admin:moderate_content", "admin:suspend_accounts"]
  )
  openCase(@body request: OpenModerationCaseRequest):
    | OK<ModerationCase>
    | ModerationErrors
    | Vetchium.Problem.ModerationTargetNotFoundErrorResponse;

  @route("/dismiss-moderation-reports")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-permission",
    "admin:moderate_content"
  )
  dismissReports(@body request: DismissModerationReportsRequest):
    | Done
    | CaseWriteErrors;

  @route("/hide-content")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-permission",
    "admin:moderate_content"
  )
  hideContent(@body request: ModerationDecisionRequest): Done | CaseWriteErrors;

  @route("/restore-content")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-permission",
    "admin:moderate_content"
  )
  restoreContent(@body request: ModerationReversalRequest):
    | Done
    | CaseWriteErrors;

  @route("/delete-content")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-permission",
    "admin:delete_content"
  )
  deleteContent(@body request: ModerationDecisionRequest):
    | Done
    | CaseWriteErrors;

  @route("/suspend-account")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-permission",
    "admin:suspend_accounts"
  )
  suspendAccount(@body request: ModerationDecisionRequest):
    | Done
    | CaseWriteErrors;

  @route("/reinstate-account")
  @post
  @useAuth(BearerAuth)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-required-permission",
    "admin:suspend_accounts"
  )
  reinstateAccount(@body request: ModerationReversalRequest):
    | Done
    | CaseWriteErrors;
}
