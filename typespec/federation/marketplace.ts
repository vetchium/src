import {
  type EmailAddress,
  isEmailAddress,
  normalizeEmailAddress,
} from "../common/common.ts";
import { type DisplayName, isDisplayName } from "../common/localization.ts";
import { isPaginationKey, type PaginationKey } from "../common/pagination.ts";
import type { HubHandle, HubUserDID } from "../hub/types.ts";
import { isHubHandle, isHubUserDID } from "../hub/types.ts";
import type { Capability } from "../orgs/marketplace/capabilities.ts";
import { isCapability } from "../orgs/marketplace/capabilities.ts";
import type {
  ChatRequestDeclineScope,
  ChatRequestDirection,
  ChatRequestNote,
  ChatRequestNumber,
  ChatRequestState,
  ConversationMessage,
  ConversationReadOnlyReason,
  MessageNumber,
  MessageText,
} from "../orgs/marketplace/contacts/contacts.ts";
import {
  chatRequestDeclineScopes,
  chatRequestDirections,
  chatRequestStates,
  isChatRequestNote,
  isChatRequestNumber,
  isMessageNumber,
  isMessageText,
  isOpeningSuggestion,
  maxPage as maxContactPage,
  normalizeChatRequestNote,
} from "../orgs/marketplace/contacts/contacts.ts";
import type {
  Engagement,
  EngagementID,
  EngagementParty,
  EngagementState,
  EngagementVersion,
} from "../orgs/marketplace/engagements.ts";
import {
  isEngagementID,
  isEngagementParty,
  isEngagementState,
  maxEngagementNote,
  maxEngagementReference,
} from "../orgs/marketplace/engagements.ts";
import { isStorableText } from "../orgs/marketplace/listings.ts";
import type {
  ChangeInterviewRequest,
  InterviewReference,
  RecordAssessmentRequest,
  RecordBackgroundCheckResultRequest,
  RecordInterviewOutcomeRequest,
  ScheduleInterviewRequest,
  SubmitInterviewFeedbackRequest,
  WorkID,
} from "../orgs/marketplace/work/work.ts";
import {
  normalizeChangeInterviewRequest,
  normalizeRecordAssessmentRequest,
  normalizeRecordBackgroundCheckResultRequest,
  normalizeScheduleInterviewRequest,
  normalizeSubmitInterviewFeedbackRequest,
  validateChangeInterviewRequest,
  validateInterviewReference,
  validateRecordAssessmentRequest,
  validateRecordBackgroundCheckResultRequest,
  validateRecordInterviewOutcomeRequest,
  validateScheduleInterviewRequest,
  validateSubmitInterviewFeedbackRequest,
  validateWorkReference,
} from "../orgs/marketplace/work/work.ts";
import type { OpeningNumber } from "../orgs/openings/types.ts";
import {
  isOrgDID,
  isOrgDomain,
  type OrgDID,
  type OrgDomain,
} from "../orgs/types.ts";
import type { CommandKind } from "./commands.ts";
import type { AggregateType, EventKind } from "./events.ts";

/**
 * Engagement commands are sent by the provider's tenant to the consumer's
 * tenant, which is authoritative for the engagement. Their authority
 * principal is the consumer Org and their aggregate id is the engagement id.
 */
export const EngagementAcceptKind: CommandKind = "engagement-accept";
export const EngagementDeclineKind: CommandKind = "engagement-decline";
export const EngagementEndKind: CommandKind = "engagement-end";
export const EngagementSetReferenceKind: CommandKind =
  "engagement-set-reference";

/**
 * The event the consumer's tenant enqueues on every change of an engagement
 * for the provider's tenant, which keeps one non-authoritative projection row
 * per engagement.
 */
export const EngagementChangedKind: EventKind = "engagement-changed";

/** Versions engagement-changed by the engagement's version; its aggregate id
 * is the engagement id. */
export const EngagementAggregate: AggregateType = "org_engagement";

/** One Org of an engagement as the consumer's tenant recorded it. */
export interface EngagementSnapshotOrg {
  org_did: OrgDID;
  domain: OrgDomain;
  display_name: string;
}

function validateSnapshotOrg(
  org: EngagementSnapshotOrg,
  prefix: string,
): string[] {
  const fields: string[] = [];
  if (!isOrgDID(org.org_did)) fields.push(`${prefix}.org_did`);
  if (!isOrgDomain(org.domain)) fields.push(`${prefix}.domain`);
  if (org.display_name.trim() === "") fields.push(`${prefix}.display_name`);
  return fields;
}

/**
 * An engagement in full: the stored `200` result of every engagement command
 * and the payload of engagement-changed.
 */
export interface EngagementSnapshot {
  engagement_id: EngagementID;
  version: EngagementVersion;
  consumer: EngagementSnapshotOrg;
  provider: EngagementSnapshotOrg;
  capability: Capability;
  state: EngagementState;
  message?: string;
  consumer_reference?: string;
  provider_reference?: string;
  end_note?: string;
  ended_by?: EngagementParty;
  proposed_at: string;
  expires_at: string;
  decided_at?: string;
  ended_at?: string;
  updated_at: string;
}

export function validateEngagementSnapshot(
  snapshot: EngagementSnapshot,
): string[] {
  const fields: string[] = [];
  if (!isEngagementID(snapshot.engagement_id)) fields.push("engagement_id");
  if (!Number.isInteger(snapshot.version) || snapshot.version < 1)
    fields.push("version");
  fields.push(...validateSnapshotOrg(snapshot.consumer, "consumer"));
  fields.push(...validateSnapshotOrg(snapshot.provider, "provider"));
  if (snapshot.consumer.org_did === snapshot.provider.org_did)
    fields.push("provider.org_did");
  if (!isCapability(snapshot.capability)) fields.push("capability");
  if (!isEngagementState(snapshot.state)) fields.push("state");
  if (snapshot.ended_by !== undefined && !isEngagementParty(snapshot.ended_by))
    fields.push("ended_by");
  const proposed = Date.parse(snapshot.proposed_at);
  if (Number.isNaN(proposed)) fields.push("proposed_at");
  if (!(Date.parse(snapshot.expires_at) > proposed)) fields.push("expires_at");
  if (Date.parse(snapshot.updated_at) < proposed) fields.push("updated_at");
  return fields;
}

/**
 * Derives the engagement as the Org on `side` sees it: the other Org is the
 * counterparty.
 */
export function engagementView(
  snapshot: EngagementSnapshot,
  side: EngagementParty,
): Engagement {
  const other = side === "provider" ? snapshot.consumer : snapshot.provider;
  const view: Engagement = {
    id: snapshot.engagement_id,
    version: snapshot.version,
    counterparty: { domain: other.domain, display_name: other.display_name },
    capability: snapshot.capability,
    state: snapshot.state,
    proposed_at: snapshot.proposed_at,
    expires_at: snapshot.expires_at,
    updated_at: snapshot.updated_at,
  };
  if (snapshot.message !== undefined) view.message = snapshot.message;
  if (snapshot.consumer_reference !== undefined)
    view.consumer_reference = snapshot.consumer_reference;
  if (snapshot.provider_reference !== undefined)
    view.provider_reference = snapshot.provider_reference;
  if (snapshot.end_note !== undefined) view.end_note = snapshot.end_note;
  if (snapshot.ended_by !== undefined) view.ended_by = snapshot.ended_by;
  if (snapshot.decided_at !== undefined) view.decided_at = snapshot.decided_at;
  if (snapshot.ended_at !== undefined) view.ended_at = snapshot.ended_at;
  return view;
}

/**
 * What every provider command carries: the engagement and the version the
 * provider read, the provider Org that acts (the command's initiator), its
 * current display name, and the acting user's display name.
 */
export interface EngagementActorPayload {
  engagement_id: EngagementID;
  version: EngagementVersion;
  provider_org_did: OrgDID;
  provider_display_name: string;
  actor_display_name: string;
}

export function normalizeEngagementActorPayload<
  T extends EngagementActorPayload,
>(payload: T): T {
  return {
    ...payload,
    provider_display_name: payload.provider_display_name.trim(),
    actor_display_name: payload.actor_display_name.trim(),
  };
}

export function validateEngagementActorPayload(
  payload: EngagementActorPayload,
): string[] {
  const fields: string[] = [];
  if (!isEngagementID(payload.engagement_id)) fields.push("engagement_id");
  if (!Number.isInteger(payload.version) || payload.version < 1)
    fields.push("version");
  if (!isOrgDID(payload.provider_org_did)) fields.push("provider_org_did");
  for (const field of [
    "provider_display_name",
    "actor_display_name",
  ] as const) {
    const length = Array.from(payload[field]).length;
    if (length < 1 || length > 200) fields.push(field);
  }
  return fields;
}

/** Payload of `engagement-accept` and `engagement-decline`. */
export type EngagementDecisionPayload = EngagementActorPayload;

/** Payload of `engagement-end`. */
export interface EngagementEndPayload extends EngagementActorPayload {
  note?: string;
}

function validText(value: string, limit: number): boolean {
  const length = Array.from(value).length;
  return length >= 1 && length <= limit && isStorableText(value);
}

export function validateEngagementEndPayload(
  payload: EngagementEndPayload,
): string[] {
  const fields = validateEngagementActorPayload(payload);
  if (payload.note !== undefined && !validText(payload.note, maxEngagementNote))
    fields.push("note");
  return fields;
}

/** Payload of `engagement-set-reference`; an absent reference clears it. */
export interface EngagementReferencePayload extends EngagementActorPayload {
  reference?: string;
}

export function validateEngagementReferencePayload(
  payload: EngagementReferencePayload,
): string[] {
  const fields = validateEngagementActorPayload(payload);
  if (
    payload.reference !== undefined &&
    !validText(payload.reference, maxEngagementReference)
  )
    fields.push("reference");
  return fields;
}

/**
 * Provider work commands are sent by the provider's tenant to the client's
 * tenant, which is authoritative for the candidacy. Their authority principal
 * is the client Org, the initiator is the provider Org the payload names, and
 * their aggregate id is the work id.
 */
export const WorkScheduleInterviewKind: CommandKind = "work-schedule-interview";
export const WorkChangeInterviewKind: CommandKind = "work-change-interview";
export const WorkCancelInterviewKind: CommandKind = "work-cancel-interview";
export const WorkInterviewOutcomeKind: CommandKind =
  "work-record-interview-outcome";
export const WorkInterviewFeedbackKind: CommandKind =
  "work-submit-interview-feedback";
export const WorkAssessmentKind: CommandKind = "work-record-assessment";
export const WorkBackgroundCheckResultKind: CommandKind =
  "work-record-background-check-result";

/** What every provider work command carries. */
export interface WorkActor {
  engagement_id: EngagementID;
  work_id: WorkID;
  provider_org_did: OrgDID;
  actor_email: EmailAddress;
}

export function normalizeWorkActor<T extends WorkActor>(payload: T): T {
  return {
    ...payload,
    actor_email: normalizeEmailAddress(payload.actor_email),
  };
}

function actorFields(payload: WorkActor): string[] {
  const fields = validateWorkReference(payload);
  if (!isOrgDID(payload.provider_org_did)) fields.push("provider_org_did");
  if (!isEmailAddress(payload.actor_email)) fields.push("actor_email");
  return fields;
}

function merge(first: string[], second: string[]): string[] {
  return [...new Set([...first, ...second])];
}

export type WorkScheduleInterviewPayload = WorkActor & ScheduleInterviewRequest;
export type WorkChangeInterviewPayload = WorkActor & ChangeInterviewRequest;
export type WorkInterviewReferencePayload = WorkActor & InterviewReference;
export type WorkInterviewOutcomePayload = WorkActor &
  RecordInterviewOutcomeRequest;
export type WorkInterviewFeedbackPayload = WorkActor &
  SubmitInterviewFeedbackRequest;
export type WorkAssessmentPayload = WorkActor & RecordAssessmentRequest;
export type WorkBackgroundCheckResultPayload = WorkActor &
  RecordBackgroundCheckResultRequest;

export function normalizeWorkScheduleInterviewPayload(
  payload: WorkScheduleInterviewPayload,
): WorkScheduleInterviewPayload {
  return {
    ...normalizeScheduleInterviewRequest(payload),
    ...normalizeWorkActor(payload),
  };
}

export function validateWorkScheduleInterviewPayload(
  payload: WorkScheduleInterviewPayload,
): string[] {
  return merge(actorFields(payload), validateScheduleInterviewRequest(payload));
}

export function normalizeWorkChangeInterviewPayload(
  payload: WorkChangeInterviewPayload,
): WorkChangeInterviewPayload {
  return {
    ...normalizeChangeInterviewRequest(payload),
    ...normalizeWorkActor(payload),
  };
}

export function validateWorkChangeInterviewPayload(
  payload: WorkChangeInterviewPayload,
): string[] {
  return merge(actorFields(payload), validateChangeInterviewRequest(payload));
}

export function validateWorkInterviewReferencePayload(
  payload: WorkInterviewReferencePayload,
): string[] {
  return merge(actorFields(payload), validateInterviewReference(payload));
}

export function validateWorkInterviewOutcomePayload(
  payload: WorkInterviewOutcomePayload,
): string[] {
  return merge(
    actorFields(payload),
    validateRecordInterviewOutcomeRequest(payload),
  );
}

export function normalizeWorkInterviewFeedbackPayload(
  payload: WorkInterviewFeedbackPayload,
): WorkInterviewFeedbackPayload {
  return {
    ...normalizeSubmitInterviewFeedbackRequest(payload),
    ...normalizeWorkActor(payload),
  };
}

export function validateWorkInterviewFeedbackPayload(
  payload: WorkInterviewFeedbackPayload,
): string[] {
  return merge(
    actorFields(payload),
    validateSubmitInterviewFeedbackRequest(payload),
  );
}

export function normalizeWorkAssessmentPayload(
  payload: WorkAssessmentPayload,
): WorkAssessmentPayload {
  return {
    ...normalizeRecordAssessmentRequest(payload),
    ...normalizeWorkActor(payload),
  };
}

export function validateWorkAssessmentPayload(
  payload: WorkAssessmentPayload,
): string[] {
  return merge(actorFields(payload), validateRecordAssessmentRequest(payload));
}

export function normalizeWorkBackgroundCheckResultPayload(
  payload: WorkBackgroundCheckResultPayload,
): WorkBackgroundCheckResultPayload {
  return {
    ...normalizeRecordBackgroundCheckResultRequest(payload),
    ...normalizeWorkActor(payload),
  };
}

export function validateWorkBackgroundCheckResultPayload(
  payload: WorkBackgroundCheckResultPayload,
): string[] {
  return merge(
    actorFields(payload),
    validateRecordBackgroundCheckResultRequest(payload),
  );
}

/** The event the agency's tenant enqueues when it creates or deletes a Contact. */
export const AgencyPointerChangedKind: EventKind = "agency-pointer-changed";

/** Versions agency-pointer-changed by the Contact's pointer version; the id is contactAggregateID. */
export const AgencyPointerAggregate: AggregateType = "agency_pointer";

/**
 * Names the pair of an agency and a Hub user, which a Contact, its
 * conversation, and the Hub user's pointer share.
 */
export function contactAggregateID(
  agency: OrgDID,
  hubUser: HubUserDID,
): string {
  return `${agency}:${hubUser}`;
}

export interface AgencyPointerChangedPayload {
  agency_org_did: OrgDID;
  hub_user_did: HubUserDID;
  /** False when the Contact is gone. */
  present: boolean;
  has_conversation?: boolean;
  agency_display_name?: string;
  agency_domain?: OrgDomain;
  last_activity_at?: string;
  read_only_reason?: ConversationReadOnlyReason;
  suggestions?: AgencyPointerSuggestion[];
  /**
   * How many messages the agency has sent since the Contact was created;
   * absent when none.
   */
  agency_message_count?: number;
  /** Until when the agency may write; absent when it may not. */
  agency_may_write_until?: string;
  /** Until when the Hub user may write; absent when they may not. */
  hub_may_write_until?: string;
  /** The latest chat request between the two, never its note. */
  request?: AgencyPointerRequest;
  /** The agency sent the Hub user a new chat request; triggers an email. */
  new_agency_request?: boolean;
  /** The agency accepted the Hub user's request; triggers an email. */
  request_accepted_by_agency?: boolean;
}

/** A chat request as the Hub user's pointer keeps it. */
export interface AgencyPointerRequest {
  request_number: ChatRequestNumber;
  direction: ChatRequestDirection;
  state: ChatRequestState;
  consumer_domain: OrgDomain;
  opening_number: OpeningNumber;
  sent_at: string;
  answered_at?: string;
  decline_scope?: ChatRequestDeclineScope;
  blocked_until?: string;
}

export function validateAgencyPointerRequest(
  request: AgencyPointerRequest,
): string[] {
  const fields: string[] = [];
  if (!isChatRequestNumber(request.request_number))
    fields.push("request.request_number");
  if (!chatRequestDirections.includes(request.direction))
    fields.push("request.direction");
  if (!chatRequestStates.includes(request.state)) fields.push("request.state");
  if (
    !isOpeningSuggestion({
      consumer_domain: request.consumer_domain,
      opening_number: request.opening_number,
    })
  )
    fields.push("request.opening");
  const scope = request.decline_scope;
  if (
    (request.state === "declined") !== (scope !== undefined) ||
    (scope !== undefined && !chatRequestDeclineScopes.includes(scope))
  )
    fields.push("request.decline_scope");
  if ((request.blocked_until !== undefined) !== (scope === "sender"))
    fields.push("request.blocked_until");
  return fields;
}

/** An Opening the agency suggested in the conversation, as the pointer keeps it. */
export interface AgencyPointerSuggestion {
  consumer_domain: OrgDomain;
  opening_number: OpeningNumber;
  sent_at: string;
}

/**
 * Chat request commands from the Hub user's tenant; the agency's tenant
 * numbers requests. Their aggregate id is contactAggregateID.
 */
export const HubChatRequestKind: CommandKind = "hub-chat-request";
export const HubChatRequestAnswerKind: CommandKind = "hub-chat-request-answer";

function hubUserFields(
  did: HubUserDID,
  name: DisplayName,
  handle: HubHandle,
): string[] {
  const fields: string[] = [];
  if (!isHubUserDID(did)) fields.push("hub_user_did");
  if (!isDisplayName(name)) fields.push("hub_user_display_name");
  if (!isHubHandle(handle)) fields.push("hub_user_handle");
  return fields;
}

function isWindowSeconds(value: number): boolean {
  return Number.isSafeInteger(value) && value >= 1;
}

/**
 * A Hub user asks an agency assigned to a published Opening to open the
 * conversation.
 */
export interface HubChatRequestPayload {
  agency_org_did: OrgDID;
  hub_user_did: HubUserDID;
  hub_user_display_name: DisplayName;
  hub_user_handle: HubHandle;
  consumer_domain: OrgDomain;
  opening_number: OpeningNumber;
  note?: ChatRequestNote;
  /** The Hub tenant's conversation window. */
  window_seconds: number;
  /** The Hub user's "Agencies may send me chat requests" is off. */
  requests_off: boolean;
}

export function validateHubChatRequestPayload(
  payload: HubChatRequestPayload,
): string[] {
  const fields: string[] = [];
  if (!isOrgDID(payload.agency_org_did)) fields.push("agency_org_did");
  fields.push(
    ...hubUserFields(
      payload.hub_user_did,
      payload.hub_user_display_name,
      payload.hub_user_handle,
    ),
  );
  if (
    !isOpeningSuggestion({
      consumer_domain: payload.consumer_domain,
      opening_number: payload.opening_number,
    })
  )
    fields.push("consumer_domain", "opening_number");
  if (
    payload.note !== undefined &&
    (!isChatRequestNote(payload.note) ||
      payload.note !== normalizeChatRequestNote(payload.note))
  )
    fields.push("note");
  if (!isWindowSeconds(payload.window_seconds)) fields.push("window_seconds");
  return fields;
}

/** The stored `200` result of `hub-chat-request`. */
export interface HubChatRequestResult {
  request: AgencyPointerRequest;
}

export function validateHubChatRequestResult(
  result: HubChatRequestResult,
): string[] {
  const fields = validateAgencyPointerRequest(result.request);
  if (result.request.direction !== "to_agency")
    fields.push("request.direction");
  return fields;
}

/** The Hub user accepts or declines an agency's request; `scope` exactly when declining. */
export interface HubChatRequestAnswerPayload {
  agency_org_did: OrgDID;
  request_number: ChatRequestNumber;
  hub_user_did: HubUserDID;
  hub_user_display_name: DisplayName;
  hub_user_handle: HubHandle;
  accept: boolean;
  scope?: ChatRequestDeclineScope;
  window_seconds: number;
}

export function validateHubChatRequestAnswerPayload(
  payload: HubChatRequestAnswerPayload,
): string[] {
  const fields: string[] = [];
  if (!isOrgDID(payload.agency_org_did)) fields.push("agency_org_did");
  if (!isChatRequestNumber(payload.request_number))
    fields.push("request_number");
  fields.push(
    ...hubUserFields(
      payload.hub_user_did,
      payload.hub_user_display_name,
      payload.hub_user_handle,
    ),
  );
  if (
    payload.accept === (payload.scope !== undefined) ||
    (payload.scope !== undefined &&
      !chatRequestDeclineScopes.includes(payload.scope))
  )
    fields.push("scope");
  if (!isWindowSeconds(payload.window_seconds)) fields.push("window_seconds");
  return fields;
}

/** Conversation commands from the Hub user's tenant; the id is contactAggregateID. */
export const HubConversationReplyKind: CommandKind = "hub-conversation-reply";
export const HubConversationMessageDeleteKind: CommandKind =
  "hub-conversation-message-delete";

export interface HubConversationReplyPayload {
  agency_org_did: OrgDID;
  hub_user_did: HubUserDID;
  /** The Hub user's name and handle now, which the agency records (MKT-CNV-001). */
  hub_user_display_name: DisplayName;
  hub_user_handle: HubHandle;
  text: MessageText;
  window_seconds: number;
}

export function validateHubConversationReplyPayload(
  payload: HubConversationReplyPayload,
): string[] {
  const fields: string[] = [];
  if (!isOrgDID(payload.agency_org_did)) fields.push("agency_org_did");
  if (!isHubUserDID(payload.hub_user_did)) fields.push("hub_user_did");
  if (!isDisplayName(payload.hub_user_display_name))
    fields.push("hub_user_display_name");
  if (!isHubHandle(payload.hub_user_handle)) fields.push("hub_user_handle");
  if (!isMessageText(payload.text)) fields.push("text");
  if (!isWindowSeconds(payload.window_seconds)) fields.push("window_seconds");
  return fields;
}

/**
 * The Hub user deletes the text of one of their own text messages. It never
 * carries the text; the stored `200` result is the stub.
 */
export interface HubConversationMessageDeletePayload {
  agency_org_did: OrgDID;
  hub_user_did: HubUserDID;
  message_number: MessageNumber;
}

export function validateHubConversationMessageDeletePayload(
  payload: HubConversationMessageDeletePayload,
): string[] {
  const fields: string[] = [];
  if (!isOrgDID(payload.agency_org_did)) fields.push("agency_org_did");
  if (!isHubUserDID(payload.hub_user_did)) fields.push("hub_user_did");
  if (!isMessageNumber(payload.message_number)) fields.push("message_number");
  return fields;
}

/**
 * The event the agency's tenant enqueues when an agency user deletes one of
 * the agency's text messages. It never carries the text.
 */
export const AgencyMessageDeletedKind: EventKind = "agency-message-deleted";

/** A message is deleted once, so the version is always 1. */
export const AgencyMessageAggregate: AggregateType = "agency_message";

export function agencyMessageAggregateID(
  agency: OrgDID,
  hubUser: HubUserDID,
  messageNumber: MessageNumber,
): string {
  return `${contactAggregateID(agency, hubUser)}:${messageNumber}`;
}

export interface AgencyMessageDeletedPayload {
  agency_org_did: OrgDID;
  hub_user_did: HubUserDID;
  agency_domain: OrgDomain;
  message_number: MessageNumber;
}

export function validateAgencyMessageDeletedPayload(
  payload: AgencyMessageDeletedPayload,
): string[] {
  const fields: string[] = [];
  if (!isOrgDID(payload.agency_org_did)) fields.push("agency_org_did");
  if (!isHubUserDID(payload.hub_user_did)) fields.push("hub_user_did");
  if (!isOrgDomain(payload.agency_domain)) fields.push("agency_domain");
  if (!isMessageNumber(payload.message_number)) fields.push("message_number");
  return fields;
}

/** Reads one page of the conversation, or with `message_number` only that message. */
export interface MeshReadConversationRequest {
  hub_user_did: HubUserDID;
  agency_org_did: OrgDID;
  message_number?: MessageNumber;
  pagination_key?: PaginationKey;
  /** Defaults to 50. */
  limit?: number;
}

export function validateMeshReadConversationRequest(
  request: MeshReadConversationRequest,
): string[] {
  const fields: string[] = [];
  if (
    request.pagination_key !== undefined &&
    !isPaginationKey(request.pagination_key)
  )
    fields.push("pagination_key");
  if (
    request.limit !== undefined &&
    (!Number.isInteger(request.limit) ||
      request.limit < 1 ||
      request.limit > maxContactPage)
  )
    fields.push("limit");
  if (!isHubUserDID(request.hub_user_did)) fields.push("hub_user_did");
  if (!isOrgDID(request.agency_org_did)) fields.push("agency_org_did");
  if (
    request.message_number !== undefined &&
    !isMessageNumber(request.message_number)
  )
    fields.push("message_number");
  return fields;
}

/**
 * One page of a conversation as the Hub user reads it. Agency messages name
 * the agency, never the agency user; no agency-side unread state is carried.
 */
export interface MeshReadConversationResponse {
  read_only_reason?: ConversationReadOnlyReason;
  agency_may_write_until?: string;
  hub_may_write_until?: string;
  /** The note of a pending chat request between the two. */
  pending_request_note?: ChatRequestNote;
  messages: ConversationMessage[];
  next_pagination_key?: PaginationKey;
}

export function validateAgencyPointerChangedPayload(
  payload: AgencyPointerChangedPayload,
): string[] {
  const fields: string[] = [];
  if (!isOrgDID(payload.agency_org_did)) fields.push("agency_org_did");
  if (!isHubUserDID(payload.hub_user_did)) fields.push("hub_user_did");
  if ((payload.agency_message_count ?? 0) < 0)
    fields.push("agency_message_count");
  if (payload.request !== undefined)
    fields.push(...validateAgencyPointerRequest(payload.request));
  return fields;
}

/** The deletion notice a Hub user's home tenant sends an agency Org. */
export const HubAccountDeletedKind: EventKind = "hub-account-deleted";

/** The account is deleted once, so the version is always 1; the id is the Hub user DID. */
export const HubAccountAggregate: AggregateType = "hub_account";

export interface HubAccountDeletedPayload {
  hub_user_did: HubUserDID;
}

export function validateHubAccountDeletedPayload(
  payload: HubAccountDeletedPayload,
): string[] {
  return isHubUserDID(payload.hub_user_did) ? [] : ["hub_user_did"];
}

/**
 * Carries "Agencies may send me chat requests" to the agency Org of a
 * pointer.
 */
export const HubAgencyRequestsChangedKind: EventKind =
  "hub-agency-requests-changed";

/** Versions the event by the setting's version; the id is contactAggregateID. */
export const AgencyContactRequestsAggregate: AggregateType =
  "agency_contact_requests";

export interface HubAgencyRequestsChangedPayload {
  agency_org_did: OrgDID;
  hub_user_did: HubUserDID;
  requests_off: boolean;
}

export function validateHubAgencyRequestsChangedPayload(
  payload: HubAgencyRequestsChangedPayload,
): string[] {
  const fields: string[] = [];
  if (!isOrgDID(payload.agency_org_did)) fields.push("agency_org_did");
  if (!isHubUserDID(payload.hub_user_did)) fields.push("hub_user_did");
  return fields;
}
