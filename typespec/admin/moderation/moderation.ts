import type { EmailAddress } from "../../common/common.ts";
import {
  isModerationAuthorText,
  isModerationDecisionReasonCode,
  isModerationInternalNote,
  isModerationReasonCodeForm,
  isModerationTargetType,
  type ModerationAuthorText,
  type ModerationDecisionReasonCode,
  type ModerationInternalNote,
  type ModerationReasonCode,
  ModerationReasonOther,
  type ModerationReportNote,
  type ModerationTargetType,
} from "../../common/moderation.ts";
import type { OpeningTagOID } from "../../common/opening_tags.ts";
import type { OpeningContent } from "../../common/openings.ts";
import {
  isPaginationKey,
  type PaginationKey,
} from "../../common/pagination.ts";
import type { ArticleImage } from "../../hub/posts/article_card.ts";
import type { HubHandle } from "../../hub/types.ts";
import type { OrgDomain } from "../../orgs/types.ts";

export type ModerationCaseID = string;
export type ModerationReference = string;
export const maxReferenceLength = 2048;

export const caseStates = ["open", "closed"] as const;
export type CaseState = (typeof caseStates)[number];

export const moderationStatuses = [
  "visible",
  "hidden",
  "deleted",
  "suspended",
] as const;
export type Status = (typeof moderationStatuses)[number];

export const moderationActions = [
  "dismiss_reports",
  "hide",
  "restore",
  "delete",
  "suspend",
  "reinstate",
] as const;
export type Action = (typeof moderationActions)[number];

export type ReportState = "open" | "dismissed" | "actioned";

export type CaseAccountState =
  | "active"
  | "disabled"
  | "suspended"
  | "admin_suspended";

/** Enough of the target for a list row. */
export interface CaseTarget {
  handle?: HubHandle;
  domain?: OrgDomain;
  title?: string;
  excerpt?: string;
}

export interface ModerationCase {
  case_id: ModerationCaseID;
  version: number;
  state: CaseState;
  status: Status;
  target_type: ModerationTargetType;
  target: CaseTarget;
  open_reports: number;
  total_reports: number;
  reason_codes: ModerationReasonCode[];
  created_at: string;
  last_activity_at: string;
}

/** The words of reported content as they are now (MOD-CAS-004). */
export interface CaseContent {
  words_removed: boolean;
  title?: string;
  body?: string;
  tags?: OpeningTagOID[];
  images: ArticleImage[];
  opening?: OpeningContent;
  created_at?: string;
}

export interface CaseAccount {
  handle?: HubHandle;
  domain?: OrgDomain;
  display_name: string;
  picture_url?: string;
  state: CaseAccountState;
  plan: string;
}

export interface ModerationDecision {
  decision_id: string;
  action: Action;
  reason_code?: ModerationReasonCode;
  author_text?: ModerationAuthorText;
  internal_note?: ModerationInternalNote;
  notify: boolean;
  decided_by_email: EmailAddress;
  decided_at: string;
}

export interface ModerationReport {
  report_id: string;
  reason_code: ModerationReasonCode;
  note?: ModerationReportNote;
  reporter_handle: HubHandle;
  state: ReportState;
  created_at: string;
}

export const defaultLimit = 20;
export const maxLimit = 50;

function validatePage(
  key: PaginationKey | undefined,
  limit: number | undefined,
): string[] {
  const fields: string[] = [];
  if (key !== undefined && !isPaginationKey(key)) fields.push("pagination_key");
  if (
    limit !== undefined &&
    (!Number.isInteger(limit) || limit < 1 || limit > maxLimit)
  ) {
    fields.push("limit");
  }
  return fields;
}

export interface ListModerationCasesRequest {
  state?: CaseState;
  target_type?: ModerationTargetType;
  reason_code?: ModerationReasonCode;
  status?: Status;
  limit?: number;
  pagination_key?: PaginationKey;
}

export function validateListModerationCasesRequest(
  request: ListModerationCasesRequest,
): string[] {
  const fields: string[] = [];
  if (request.state !== undefined && !caseStates.includes(request.state)) {
    fields.push("state");
  }
  if (
    request.target_type !== undefined &&
    !isModerationTargetType(request.target_type)
  ) {
    fields.push("target_type");
  }
  if (
    request.reason_code !== undefined &&
    !isModerationReasonCodeForm(request.reason_code)
  ) {
    fields.push("reason_code");
  }
  if (
    request.status !== undefined &&
    !moderationStatuses.includes(request.status)
  ) {
    fields.push("status");
  }
  return [...fields, ...validatePage(request.pagination_key, request.limit)];
}

export interface ListModerationCasesResponse {
  cases: ModerationCase[];
  next_pagination_key?: PaginationKey;
}

export type CountModerationCasesRequest = Record<string, never>;

/** The open cases, by target type and in total (MOD-CAS-003). */
export interface CountModerationCasesResponse {
  total: number;
  post: number;
  reply: number;
  article: number;
  opening: number;
  hub_user: number;
  org: number;
}

export interface GetModerationCaseRequest {
  case_id: ModerationCaseID;
  limit?: number;
  pagination_key?: PaginationKey;
}

export function validateGetModerationCaseRequest(
  request: GetModerationCaseRequest,
): string[] {
  const fields = isModerationCaseID(request.case_id) ? [] : ["case_id"];
  return [...fields, ...validatePage(request.pagination_key, request.limit)];
}

export interface GetModerationCaseResponse extends ModerationCase {
  content?: CaseContent;
  account?: CaseAccount;
  decisions: ModerationDecision[];
  reports: ModerationReport[];
  allowed_actions: Action[];
  next_pagination_key?: PaginationKey;
}

export function isModerationCaseID(value: ModerationCaseID): boolean {
  return /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(
    value,
  );
}

export interface OpenModerationCaseRequest {
  reference: ModerationReference;
}

export function normalizeOpenModerationCaseRequest(
  request: OpenModerationCaseRequest,
): OpenModerationCaseRequest {
  return { reference: request.reference.trim() };
}

export function validateOpenModerationCaseRequest(
  request: OpenModerationCaseRequest,
): string[] {
  const reference = request.reference.trim();
  const length = [...reference].length;
  return length < 1 ||
    length > maxReferenceLength ||
    reference.includes("\u0000")
    ? ["reference"]
    : [];
}

function validateCaseVersion(
  request: DismissModerationReportsRequest,
): string[] {
  const fields: string[] = [];
  if (!isModerationCaseID(request.case_id)) fields.push("case_id");
  if (!Number.isInteger(request.version) || request.version < 1) {
    fields.push("version");
  }
  if (
    request.internal_note !== undefined &&
    !isModerationInternalNote(request.internal_note)
  ) {
    fields.push("internal_note");
  }
  return fields;
}

export interface DismissModerationReportsRequest {
  case_id: ModerationCaseID;
  version: number;
  internal_note?: ModerationInternalNote;
}

export function normalizeDismissModerationReportsRequest(
  request: DismissModerationReportsRequest,
): DismissModerationReportsRequest {
  return request.internal_note === undefined
    ? { ...request }
    : { ...request, internal_note: request.internal_note.trim() };
}

export function validateDismissModerationReportsRequest(
  request: DismissModerationReportsRequest,
): string[] {
  return validateCaseVersion(request);
}

/** The body of hide-content, delete-content, and suspend-account. */
export interface ModerationDecisionRequest {
  case_id: ModerationCaseID;
  version: number;
  reason_code: ModerationDecisionReasonCode;
  author_text?: ModerationAuthorText;
  internal_note?: ModerationInternalNote;
  notify?: boolean;
}

export function normalizeModerationDecisionRequest(
  request: ModerationDecisionRequest,
): ModerationDecisionRequest {
  const normalized = { ...request };
  if (request.author_text !== undefined) {
    normalized.author_text = request.author_text.trim();
  }
  if (request.internal_note !== undefined) {
    normalized.internal_note = request.internal_note.trim();
  }
  return normalized;
}

export function validateModerationDecisionRequest(
  request: ModerationDecisionRequest,
): string[] {
  const fields = validateCaseVersion(request);
  if (!isModerationDecisionReasonCode(request.reason_code)) {
    fields.push("reason_code");
  }
  if (
    request.author_text === undefined
      ? request.reason_code === ModerationReasonOther
      : !isModerationAuthorText(request.author_text)
  ) {
    fields.push("author_text");
  }
  return fields;
}

/** The body of restore-content and reinstate-account. */
export interface ModerationReversalRequest {
  case_id: ModerationCaseID;
  version: number;
  internal_note?: ModerationInternalNote;
  notify?: boolean;
}

export function normalizeModerationReversalRequest(
  request: ModerationReversalRequest,
): ModerationReversalRequest {
  return request.internal_note === undefined
    ? { ...request }
    : { ...request, internal_note: request.internal_note.trim() };
}

export function validateModerationReversalRequest(
  request: ModerationReversalRequest,
): string[] {
  return validateCaseVersion(request);
}
