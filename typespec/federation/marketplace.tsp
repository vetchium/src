import "../common/localization.tsp";
import "../hub/types.tsp";
import "../orgs/marketplace/capabilities.tsp";
import "../orgs/marketplace/contacts/contacts.tsp";
import "../orgs/marketplace/engagements.tsp";
import "../orgs/marketplace/work/work.tsp";
import "../orgs/openings/types.tsp";
import "../orgs/types.tsp";
import "../problem/federation/commands.tsp";
import "../problem/orgs/marketplace.tsp";
import "../problem/orgs/openings.tsp";

namespace Vetchium.Federation.Marketplace;

/** One Org of an engagement as the consumer's tenant recorded it. */
model EngagementSnapshotOrg {
  org_did: Vetchium.Orgs.OrgDID;
  domain: Vetchium.Orgs.OrgDomain;
  display_name: string;
}

/**
 * An engagement in full: the stored `200` result of every engagement command
 * and the payload of `engagement-changed`. Consumer and provider each derive
 * their own `Engagement` view from it.
 */
model EngagementSnapshot {
  engagement_id: Vetchium.Orgs.Marketplace.EngagementID;
  version: Vetchium.Orgs.Marketplace.EngagementVersion;
  consumer: EngagementSnapshotOrg;
  provider: EngagementSnapshotOrg;
  capability: Vetchium.Orgs.Marketplace.Capability;
  state: Vetchium.Orgs.Marketplace.EngagementState;
  message?: string;
  consumer_reference?: string;
  provider_reference?: string;
  end_note?: string;
  ended_by?: Vetchium.Orgs.Marketplace.EngagementParty;
  proposed_at: utcDateTime;
  expires_at: utcDateTime;
  decided_at?: utcDateTime;
  ended_at?: utcDateTime;
  updated_at: utcDateTime;
}

/**
 * What every provider command carries: the engagement and the version the
 * provider read, the provider Org that acts (the command's initiator), its
 * current display name, and the acting user's display name. The consumer's
 * tenant records the last two in its audit event and refreshes the provider's
 * display name. The authority principal is the consumer Org and the
 * aggregate id is the engagement id.
 */
model EngagementActorPayload {
  engagement_id: Vetchium.Orgs.Marketplace.EngagementID;
  version: Vetchium.Orgs.Marketplace.EngagementVersion;
  provider_org_did: Vetchium.Orgs.OrgDID;
  provider_display_name: string;
  actor_display_name: string;
}

/** Payload of `engagement-accept` and `engagement-decline`. */
alias EngagementDecisionPayload = EngagementActorPayload;

/** Payload of `engagement-end`. */
model EngagementEndPayload {
  ...EngagementActorPayload;
  note?: string;
}

/** Payload of `engagement-set-reference`; an absent reference clears it. */
model EngagementReferencePayload {
  ...EngagementActorPayload;
  reference?: string;
}

/**
 * The deterministic rejections of the engagement commands, stored as the
 * command's outcome.
 */
alias EngagementRejections =
  | Vetchium.Problem.OrgEngagementNotFoundErrorResponse
  | Vetchium.Problem.OrgEngagementStateConflictErrorResponse
  | Vetchium.Problem.OrgEngagementVersionConflictErrorResponse
  | Vetchium.Problem.FederationInitiatorMismatchErrorResponse;

/**
 * What every provider work command carries: the work and its engagement, the
 * provider Org that acts (the command's initiator), and the acting user's
 * email address. The authority principal is the client Org and the aggregate
 * id is the work id.
 */
model WorkActor {
  engagement_id: Vetchium.Orgs.Marketplace.EngagementID;
  work_id: Vetchium.Orgs.Marketplace.Work.WorkID;
  provider_org_did: Vetchium.Orgs.OrgDID;
  actor_email: Vetchium.EmailAddress;
}

/** Payload of `work-schedule-interview`. */
model WorkScheduleInterviewPayload {
  ...WorkActor;
  ...Vetchium.Orgs.Applications.InterviewDetails;
}

/** Payload of `work-change-interview`. */
model WorkChangeInterviewPayload {
  ...WorkActor;
  interview_number: Vetchium.Orgs.Applications.InterviewNumber;
  ...Vetchium.Orgs.Applications.InterviewDetails;
}

/** Payload of `work-cancel-interview`. */
model WorkInterviewReferencePayload {
  ...WorkActor;
  interview_number: Vetchium.Orgs.Applications.InterviewNumber;
}

/** Payload of `work-record-interview-outcome`. */
model WorkInterviewOutcomePayload {
  ...WorkActor;
  interview_number: Vetchium.Orgs.Applications.InterviewNumber;
  outcome: Vetchium.Orgs.Applications.InterviewOutcome;
}

/** Payload of `work-submit-interview-feedback`; the actor is the interviewer. */
model WorkInterviewFeedbackPayload {
  ...WorkActor;
  interview_number: Vetchium.Orgs.Applications.InterviewNumber;
  recommendation: Vetchium.Orgs.Applications.InterviewRecommendation;
  notes: Vetchium.Orgs.Applications.InterviewFeedbackNotes;

  @maxItems(10)
  criteria_answers?: Vetchium.Orgs.Applications.CriterionAnswer[];
}

/** Payload of `work-record-assessment`. */
model WorkAssessmentPayload {
  ...WorkActor;
  outcome: Vetchium.Orgs.Applications.AssessmentOutcome;
  score?: Vetchium.Orgs.Applications.AssessmentScore;
  notes?: Vetchium.Orgs.Applications.ResultNotes;
  report_url?: Vetchium.Hub.Profile.WebsiteURL;
}

/** Payload of `work-record-background-check-result`. */
model WorkBackgroundCheckResultPayload {
  ...WorkActor;
  check_type: Vetchium.Orgs.Hiring.CheckType;
  outcome: Vetchium.Orgs.Applications.CheckOutcome;
  notes?: Vetchium.Orgs.Applications.ResultNotes;
  report_url?: Vetchium.Hub.Profile.WebsiteURL;
}

/**
 * The deterministic rejections of the provider work commands, stored as the
 * command's outcome. A work item the provider may not reach is one answer
 * whatever the reason (MKT-ACC-004).
 */
alias WorkRejections =
  | Vetchium.Problem.OrgEngagementWorkNotFoundErrorResponse
  | Vetchium.Problem.OrgInterviewLimitReachedErrorResponse
  | Vetchium.Problem.OrgInterviewInterviewersInvalidErrorResponse
  | Vetchium.Problem.OrgInterviewNotFoundErrorResponse
  | Vetchium.Problem.OrgInterviewStateConflictErrorResponse
  | Vetchium.Problem.OrgInterviewFeedbackExistsErrorResponse
  | Vetchium.Problem.OrgInterviewFeedbackAnswersInvalidErrorResponse
  | Vetchium.Problem.OrgOpeningHiddenErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.FederationInitiatorMismatchErrorResponse;

/**
 * The payload of `agency-pointer-changed`, which the agency's tenant enqueues
 * for the Hub user's home tenant when it creates a Contact (`present`) or
 * deletes one. The tenant keeps one agency pointer per Contact (MKT-DAT-003).
 * The aggregate id is `<agency_org_did>:<hub_user_did>` and its version is
 * the Contact's pointer version; the origin is the agency Org.
 */
model AgencyPointerChangedPayload {
  agency_org_did: Vetchium.Orgs.OrgDID;
  hub_user_did: Vetchium.Hub.HubUserDID;
  present: boolean;
  has_conversation?: boolean;
  agency_display_name?: string;
  agency_domain?: Vetchium.Orgs.OrgDomain;
  last_activity_at?: utcDateTime;
  read_only_reason?: Vetchium.Orgs.Marketplace.Contacts.ConversationReadOnlyReason;
  suggestions?: AgencyPointerSuggestion[];

  /**
   * How many messages the agency has sent since the Contact was created;
   * absent when none. The Hub user's tenant adds the increase to its unread
   * count, so an event that a later one supersedes loses no message.
   */
  agency_message_count?: int32;

  /** Until when the agency may write; absent when it may not (MKT-REQ-004). */
  agency_may_write_until?: utcDateTime;

  /** Until when the Hub user may write; absent when they may not. */
  hub_may_write_until?: utcDateTime;

  /** The latest chat request between the two, never its note. */
  request?: AgencyPointerRequest;

  /** The agency sent the Hub user a new chat request; triggers an email. */
  new_agency_request?: boolean;

  /** The agency accepted the Hub user's request; triggers an email. */
  request_accepted_by_agency?: boolean;
}

/** A chat request as the Hub user's pointer keeps it (MKT-DAT-003). */
model AgencyPointerRequest {
  request_number: Vetchium.Orgs.Marketplace.Contacts.ChatRequestNumber;
  direction: Vetchium.Orgs.Marketplace.Contacts.ChatRequestDirection;
  state: Vetchium.Orgs.Marketplace.Contacts.ChatRequestState;
  consumer_domain: Vetchium.Orgs.OrgDomain;
  opening_number: Vetchium.Orgs.Openings.OpeningNumber;
  sent_at: utcDateTime;
  answered_at?: utcDateTime;
  decline_scope?: Vetchium.Orgs.Marketplace.Contacts.ChatRequestDeclineScope;
  blocked_until?: utcDateTime;
}

/** An Opening the agency suggested in the conversation, as the pointer keeps it. */
model AgencyPointerSuggestion {
  consumer_domain: Vetchium.Orgs.OrgDomain;
  opening_number: Vetchium.Orgs.Openings.OpeningNumber;
  sent_at: utcDateTime;
}

/**
 * Payload of `hub-conversation-reply`. The authority is the agency Org, the
 * initiator the Hub user, and the aggregate id
 * `<agency_org_did>:<hub_user_did>`.
 */
model HubConversationReplyPayload {
  agency_org_did: Vetchium.Orgs.OrgDID;
  hub_user_did: Vetchium.Hub.HubUserDID;

  /** The Hub user's name and handle now, which the agency records (MKT-CNV-001). */
  hub_user_display_name: Vetchium.DisplayName;

  hub_user_handle: Vetchium.Hub.HubHandle;
  text: Vetchium.Orgs.Marketplace.Contacts.MessageText;
  window_seconds: ConversationWindowSeconds;
}

/**
 * The Hub user's conversation window in seconds (MKT-REQ-004), which every
 * Hub command about a conversation carries.
 */
@minValue(1)
scalar ConversationWindowSeconds extends int64;

/**
 * Payload of `hub-chat-request`: a Hub user asks an agency assigned to a
 * `published` Opening to open the conversation (MKT-DAT-014). The agency's
 * tenant numbers the request; the aggregate id is
 * `<agency_org_did>:<hub_user_did>`, so a repeat with the same key replays
 * the first request. The authority is the agency Org and the initiator the
 * Hub user.
 */
model HubChatRequestPayload {
  agency_org_did: Vetchium.Orgs.OrgDID;
  hub_user_did: Vetchium.Hub.HubUserDID;
  hub_user_display_name: Vetchium.DisplayName;
  hub_user_handle: Vetchium.Hub.HubHandle;
  consumer_domain: Vetchium.Orgs.OrgDomain;
  opening_number: Vetchium.Orgs.Openings.OpeningNumber;
  note?: Vetchium.Orgs.Marketplace.Contacts.ChatRequestNote;
  window_seconds: ConversationWindowSeconds;

  /** The Hub user's "Agencies may send me chat requests" is off. */
  requests_off: boolean;
}

/**
 * The stored `200` result of `hub-chat-request`: the request as the pointer
 * keeps it.
 */
model HubChatRequestResult {
  request: AgencyPointerRequest;
}

/**
 * Payload of `hub-chat-request-answer`: the Hub user accepts or declines an
 * agency's request. `scope` is present exactly when declining. The aggregate
 * id is `<agency_org_did>:<hub_user_did>`.
 */
model HubChatRequestAnswerPayload {
  agency_org_did: Vetchium.Orgs.OrgDID;
  request_number: Vetchium.Orgs.Marketplace.Contacts.ChatRequestNumber;
  hub_user_did: Vetchium.Hub.HubUserDID;
  hub_user_display_name: Vetchium.DisplayName;
  hub_user_handle: Vetchium.Hub.HubHandle;
  accept: boolean;
  scope?: Vetchium.Orgs.Marketplace.Contacts.ChatRequestDeclineScope;
  window_seconds: ConversationWindowSeconds;
}

/**
 * Payload of `hub-conversation-message-delete`: the Hub user deletes the text
 * of one of their own text messages (MKT-CNV-007). It never carries the text,
 * which only the Hub user's tenant records. The aggregate id is
 * `<agency_org_did>:<hub_user_did>`; the stored `200` result is the stub.
 */
model HubConversationMessageDeletePayload {
  agency_org_did: Vetchium.Orgs.OrgDID;
  hub_user_did: Vetchium.Hub.HubUserDID;
  message_number: Vetchium.Orgs.Marketplace.Contacts.MessageNumber;
}

/**
 * The payload of `agency-message-deleted`, which the agency's tenant enqueues
 * for the Hub user's home tenant when an agency user deletes one of the
 * agency's text messages (MKT-CNV-007). It never carries the text. The
 * aggregate id is `<agency_org_did>:<hub_user_did>:<message_number>` at
 * version 1; the origin is the agency Org.
 */
model AgencyMessageDeletedPayload {
  agency_org_did: Vetchium.Orgs.OrgDID;
  hub_user_did: Vetchium.Hub.HubUserDID;
  agency_domain: Vetchium.Orgs.OrgDomain;
  message_number: Vetchium.Orgs.Marketplace.Contacts.MessageNumber;
}

/**
 * Reads one page of the conversation, or with `message_number` only that
 * message.
 */
model MeshReadConversationRequest {
  hub_user_did: Vetchium.Hub.HubUserDID;
  agency_org_did: Vetchium.Orgs.OrgDID;
  message_number?: Vetchium.Orgs.Marketplace.Contacts.MessageNumber;
  pagination_key?: Vetchium.PaginationKey;
  limit?: Vetchium.Orgs.Marketplace.Contacts.ContactPageSize = 50;
}

/**
 * One page of a conversation as the Hub user reads it. Agency messages name
 * the agency, never the agency user; no agency-side unread state is carried.
 */
model MeshReadConversationResponse {
  read_only_reason?: Vetchium.Orgs.Marketplace.Contacts.ConversationReadOnlyReason;
  agency_may_write_until?: utcDateTime;
  hub_may_write_until?: utcDateTime;

  /** The note of a pending chat request between the two. */
  pending_request_note?: Vetchium.Orgs.Marketplace.Contacts.ChatRequestNote;

  messages: Vetchium.Orgs.Marketplace.Contacts.ConversationMessage[];
  next_pagination_key?: Vetchium.PaginationKey;
}

/**
 * The payload of `hub-account-deleted`, the deletion notice a Hub user's home
 * tenant sends an agency Org (MKT-DAT-012, MKT-DAT-013): the account the
 * agency's pointer named does not exist. The agency's tenant deletes the
 * notes on that person. The origin is the Hub user.
 */
model HubAccountDeletedPayload {
  hub_user_did: Vetchium.Hub.HubUserDID;
}

/**
 * The payload of `hub-agency-requests-changed`: the state of "Agencies may
 * send me chat requests" the agency's Contact on the Hub user keeps
 * (MKT-DAT-006). The aggregate id is `<agency_org_did>:<hub_user_did>` and
 * its version is the setting's version, so a Contact created later still
 * receives the state; the origin is the Hub user.
 */
model HubAgencyRequestsChangedPayload {
  agency_org_did: Vetchium.Orgs.OrgDID;
  hub_user_did: Vetchium.Hub.HubUserDID;
  requests_off: boolean;
}
