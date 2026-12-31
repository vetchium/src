package federation

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/hub/profile"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/orgs/applications"
	"github.com/vetchium/src/typespec/orgs/hiring"
	"github.com/vetchium/src/typespec/orgs/marketplace"
	"github.com/vetchium/src/typespec/orgs/marketplace/contacts"
	"github.com/vetchium/src/typespec/orgs/marketplace/work"
	"github.com/vetchium/src/typespec/orgs/openings"
)

// Engagement commands are sent by the provider's tenant to the consumer's
// tenant, which is authoritative for the engagement. Their authority
// principal is the consumer Org and their aggregate id is the engagement id.
const (
	EngagementAcceptKind       CommandKind = "engagement-accept"
	EngagementDeclineKind      CommandKind = "engagement-decline"
	EngagementEndKind          CommandKind = "engagement-end"
	EngagementSetReferenceKind CommandKind = "engagement-set-reference"
)

// EngagementChangedKind is the event the consumer's tenant enqueues on every
// change of an engagement for the provider's tenant, which keeps one
// non-authoritative projection row per engagement (MKT-GEN-004).
const EngagementChangedKind EventKind = "engagement-changed"

// EngagementAggregate versions engagement-changed events by the engagement's
// version. Its aggregate id is the engagement id.
const EngagementAggregate AggregateType = "org_engagement"

// EngagementSnapshotOrg is one Org of an engagement as the consumer's tenant
// recorded it.
type EngagementSnapshotOrg struct {
	OrgDID      orgs.OrgDID    `json:"org_did"`
	Domain      orgs.OrgDomain `json:"domain"`
	DisplayName string         `json:"display_name"`
}

func (o EngagementSnapshotOrg) validate(prefix string) []string {
	fields := []string{}
	if !orgs.IsOrgDID(o.OrgDID) {
		fields = append(fields, prefix+".org_did")
	}
	if !orgs.IsOrgDomain(o.Domain) {
		fields = append(fields, prefix+".domain")
	}
	if strings.TrimSpace(o.DisplayName) == "" {
		fields = append(fields, prefix+".display_name")
	}
	return fields
}

// EngagementSnapshot is an engagement in full: the stored `200` result of
// every engagement command and the payload of engagement-changed.
type EngagementSnapshot struct {
	EngagementID      marketplace.EngagementID      `json:"engagement_id"`
	Version           marketplace.EngagementVersion `json:"version"`
	Consumer          EngagementSnapshotOrg         `json:"consumer"`
	Provider          EngagementSnapshotOrg         `json:"provider"`
	Capability        marketplace.Capability        `json:"capability"`
	State             marketplace.EngagementState   `json:"state"`
	Message           *string                       `json:"message,omitempty"`
	ConsumerReference *string                       `json:"consumer_reference,omitempty"`
	ProviderReference *string                       `json:"provider_reference,omitempty"`
	EndNote           *string                       `json:"end_note,omitempty"`
	EndedBy           *marketplace.EngagementParty  `json:"ended_by,omitempty"`
	ProposedAt        time.Time                     `json:"proposed_at"`
	ExpiresAt         time.Time                     `json:"expires_at"`
	DecidedAt         *time.Time                    `json:"decided_at,omitempty"`
	EndedAt           *time.Time                    `json:"ended_at,omitempty"`
	UpdatedAt         time.Time                     `json:"updated_at"`
}

func (s EngagementSnapshot) Validate() []string {
	fields := []string{}
	if !marketplace.IsEngagementID(s.EngagementID) {
		fields = append(fields, "engagement_id")
	}
	if s.Version < 1 {
		fields = append(fields, "version")
	}
	fields = append(fields, s.Consumer.validate("consumer")...)
	fields = append(fields, s.Provider.validate("provider")...)
	if s.Consumer.OrgDID == s.Provider.OrgDID {
		fields = append(fields, "provider.org_did")
	}
	if !marketplace.IsCapability(s.Capability) {
		fields = append(fields, "capability")
	}
	if !marketplace.IsEngagementState(s.State) {
		fields = append(fields, "state")
	}
	if s.EndedBy != nil && !marketplace.IsEngagementParty(*s.EndedBy) {
		fields = append(fields, "ended_by")
	}
	if s.ProposedAt.IsZero() {
		fields = append(fields, "proposed_at")
	}
	if !s.ExpiresAt.After(s.ProposedAt) {
		fields = append(fields, "expires_at")
	}
	if s.UpdatedAt.Before(s.ProposedAt) {
		fields = append(fields, "updated_at")
	}
	return fields
}

// ViewFor derives the engagement as the Org on side sees it: the other Org is
// the counterparty.
func (s EngagementSnapshot) ViewFor(
	side marketplace.EngagementParty,
) marketplace.Engagement {
	other := s.Provider
	if side == marketplace.ProviderParty {
		other = s.Consumer
	}
	view := marketplace.Engagement{
		ID: s.EngagementID, Version: s.Version,
		Counterparty: marketplace.EngagementCounterparty{
			Domain: other.Domain, DisplayName: other.DisplayName,
		},
		Capability: s.Capability, State: s.State, Message: s.Message,
		ConsumerReference: s.ConsumerReference,
		ProviderReference: s.ProviderReference,
		EndNote:           s.EndNote, EndedBy: s.EndedBy,
		ProposedAt: s.ProposedAt.UTC(), ExpiresAt: s.ExpiresAt.UTC(),
		UpdatedAt: s.UpdatedAt.UTC(),
	}
	if s.DecidedAt != nil {
		decided := s.DecidedAt.UTC()
		view.DecidedAt = &decided
	}
	if s.EndedAt != nil {
		ended := s.EndedAt.UTC()
		view.EndedAt = &ended
	}
	return view
}

// EngagementActorPayload is what every provider command carries: the
// engagement and the version the provider read, the provider Org that acts
// (the command's initiator), its current display name, and the acting user's
// display name. The consumer's tenant records the last two in its audit
// event and refreshes the provider's display name.
type EngagementActorPayload struct {
	EngagementID        marketplace.EngagementID      `json:"engagement_id"`
	Version             marketplace.EngagementVersion `json:"version"`
	ProviderOrgDID      orgs.OrgDID                   `json:"provider_org_did"`
	ProviderDisplayName string                        `json:"provider_display_name"`
	ActorDisplayName    string                        `json:"actor_display_name"`
}

func (p *EngagementActorPayload) Normalize() {
	p.ProviderDisplayName = strings.TrimSpace(p.ProviderDisplayName)
	p.ActorDisplayName = strings.TrimSpace(p.ActorDisplayName)
}

func (p EngagementActorPayload) Validate() []string {
	fields := marketplace.EngagementTarget{
		EngagementID: p.EngagementID, Version: p.Version,
	}.Validate()
	if !orgs.IsOrgDID(p.ProviderOrgDID) {
		fields = append(fields, "provider_org_did")
	}
	if p.ProviderDisplayName == "" || len([]rune(p.ProviderDisplayName)) > 200 {
		fields = append(fields, "provider_display_name")
	}
	if p.ActorDisplayName == "" || len([]rune(p.ActorDisplayName)) > 200 {
		fields = append(fields, "actor_display_name")
	}
	return fields
}

// EngagementDecisionPayload is the payload of engagement-accept and
// engagement-decline.
type EngagementDecisionPayload = EngagementActorPayload

// EngagementEndPayload is the payload of engagement-end.
type EngagementEndPayload struct {
	EngagementActorPayload
	Note *string `json:"note,omitempty"`
}

func (p *EngagementEndPayload) Normalize() {
	p.EngagementActorPayload.Normalize()
	if p.Note != nil {
		note := strings.TrimSpace(*p.Note)
		p.Note = &note
	}
}

func (p EngagementEndPayload) Validate() []string {
	fields := p.EngagementActorPayload.Validate()
	if p.Note != nil && !marketplace.ValidEngagementText(*p.Note, marketplace.MaxEngagementNote) {
		fields = append(fields, "note")
	}
	return fields
}

// EngagementReferencePayload is the payload of engagement-set-reference; an
// absent reference clears it.
type EngagementReferencePayload struct {
	EngagementActorPayload
	Reference *string `json:"reference,omitempty"`
}

func (p *EngagementReferencePayload) Normalize() {
	p.EngagementActorPayload.Normalize()
	if p.Reference != nil {
		reference := strings.TrimSpace(*p.Reference)
		p.Reference = &reference
	}
}

func (p EngagementReferencePayload) Validate() []string {
	fields := p.EngagementActorPayload.Validate()
	if p.Reference != nil &&
		!marketplace.ValidEngagementText(*p.Reference, marketplace.MaxEngagementReference) {
		fields = append(fields, "reference")
	}
	return fields
}

// Provider work commands are sent by the provider's tenant to the client's
// tenant, which is authoritative for the candidacy. Their authority principal
// is the client Org, the initiator is the provider Org the payload names, and
// their aggregate id is the work id. Every refusal of the client's tenant is
// one answer, org-engagement-work-not-found, so a provider learns nothing
// about what it may not reach (MKT-ACC-004).
const (
	WorkScheduleInterviewKind     CommandKind = "work-schedule-interview"
	WorkChangeInterviewKind       CommandKind = "work-change-interview"
	WorkCancelInterviewKind       CommandKind = "work-cancel-interview"
	WorkInterviewOutcomeKind      CommandKind = "work-record-interview-outcome"
	WorkInterviewFeedbackKind     CommandKind = "work-submit-interview-feedback"
	WorkAssessmentKind            CommandKind = "work-record-assessment"
	WorkBackgroundCheckResultKind CommandKind = "work-record-background-check-result"
)

// WorkActor is what every provider work command carries: the work and its
// engagement, the provider Org that acts (the command's initiator), and the
// acting user's email address, who stands for the provider's user in the
// client's records.
type WorkActor struct {
	EngagementID   marketplace.EngagementID `json:"engagement_id"`
	WorkID         work.WorkID              `json:"work_id"`
	ProviderOrgDID orgs.OrgDID              `json:"provider_org_did"`
	ActorEmail     common.EmailAddress      `json:"actor_email"`
}

func (a *WorkActor) Normalize() {
	a.ActorEmail = common.NormalizeEmailAddress(a.ActorEmail)
}

func (a WorkActor) Validate() []string {
	fields := work.WorkReference{EngagementID: a.EngagementID, WorkID: a.WorkID}.Validate()
	if !orgs.IsOrgDID(a.ProviderOrgDID) {
		fields = append(fields, "provider_org_did")
	}
	if !common.IsEmailAddress(a.ActorEmail) {
		fields = append(fields, "actor_email")
	}
	return fields
}

// WorkScheduleInterviewPayload is the payload of work-schedule-interview.
type WorkScheduleInterviewPayload struct {
	WorkActor
	applications.InterviewDetails
}

func (p *WorkScheduleInterviewPayload) Normalize() {
	p.WorkActor.Normalize()
	request := work.ScheduleInterviewRequest{InterviewDetails: p.InterviewDetails}
	request.Normalize()
	p.InterviewDetails = request.InterviewDetails
}

func (p WorkScheduleInterviewPayload) Validate() []string {
	fields := p.WorkActor.Validate()
	request := work.ScheduleInterviewRequest{
		EngagementID: p.EngagementID, WorkID: p.WorkID,
		InterviewDetails: p.InterviewDetails,
	}
	return mergeFields(fields, request.Validate())
}

// WorkChangeInterviewPayload is the payload of work-change-interview.
type WorkChangeInterviewPayload struct {
	WorkActor
	InterviewNumber applications.InterviewNumber `json:"interview_number"`
	applications.InterviewDetails
}

func (p *WorkChangeInterviewPayload) Normalize() {
	p.WorkActor.Normalize()
	request := work.ChangeInterviewRequest{InterviewDetails: p.InterviewDetails}
	request.Normalize()
	p.InterviewDetails = request.InterviewDetails
}

func (p WorkChangeInterviewPayload) Validate() []string {
	request := work.ChangeInterviewRequest{
		EngagementID: p.EngagementID, WorkID: p.WorkID,
		InterviewNumber:  p.InterviewNumber,
		InterviewDetails: p.InterviewDetails,
	}
	return mergeFields(p.WorkActor.Validate(), request.Validate())
}

// WorkInterviewReferencePayload is the payload of work-cancel-interview.
type WorkInterviewReferencePayload struct {
	WorkActor
	InterviewNumber applications.InterviewNumber `json:"interview_number"`
}

func (p *WorkInterviewReferencePayload) Normalize() { p.WorkActor.Normalize() }

func (p WorkInterviewReferencePayload) Validate() []string {
	request := work.InterviewReference{
		EngagementID: p.EngagementID, WorkID: p.WorkID,
		InterviewNumber: p.InterviewNumber,
	}
	return mergeFields(p.WorkActor.Validate(), request.Validate())
}

// WorkInterviewOutcomePayload is the payload of work-record-interview-outcome.
type WorkInterviewOutcomePayload struct {
	WorkActor
	InterviewNumber applications.InterviewNumber  `json:"interview_number"`
	Outcome         applications.InterviewOutcome `json:"outcome"`
}

func (p *WorkInterviewOutcomePayload) Normalize() { p.WorkActor.Normalize() }

func (p WorkInterviewOutcomePayload) Validate() []string {
	request := work.RecordInterviewOutcomeRequest{
		EngagementID: p.EngagementID, WorkID: p.WorkID,
		InterviewNumber: p.InterviewNumber, Outcome: p.Outcome,
	}
	return mergeFields(p.WorkActor.Validate(), request.Validate())
}

// WorkInterviewFeedbackPayload is the payload of work-submit-interview-
// feedback. The actor is the interviewer who submits.
type WorkInterviewFeedbackPayload struct {
	WorkActor
	InterviewNumber applications.InterviewNumber         `json:"interview_number"`
	Recommendation  applications.InterviewRecommendation `json:"recommendation"`
	Notes           applications.InterviewFeedbackNotes  `json:"notes"`
	CriteriaAnswers []applications.CriterionAnswer       `json:"criteria_answers,omitempty"`
}

func (p *WorkInterviewFeedbackPayload) Normalize() {
	p.WorkActor.Normalize()
	request := work.SubmitInterviewFeedbackRequest{
		Notes: p.Notes, CriteriaAnswers: p.CriteriaAnswers,
	}
	request.Normalize()
	p.Notes, p.CriteriaAnswers = request.Notes, request.CriteriaAnswers
}

func (p WorkInterviewFeedbackPayload) Validate() []string {
	request := work.SubmitInterviewFeedbackRequest{
		EngagementID: p.EngagementID, WorkID: p.WorkID,
		InterviewNumber: p.InterviewNumber, Recommendation: p.Recommendation,
		Notes: p.Notes, CriteriaAnswers: p.CriteriaAnswers,
	}
	return mergeFields(p.WorkActor.Validate(), request.Validate())
}

// WorkAssessmentPayload is the payload of work-record-assessment.
type WorkAssessmentPayload struct {
	WorkActor
	Outcome   applications.AssessmentOutcome `json:"outcome"`
	Score     *applications.AssessmentScore  `json:"score,omitempty"`
	Notes     *applications.ResultNotes      `json:"notes,omitempty"`
	ReportURL *profile.WebsiteURL            `json:"report_url,omitempty"`
}

func (p *WorkAssessmentPayload) Normalize() {
	p.WorkActor.Normalize()
	request := work.RecordAssessmentRequest{Notes: p.Notes, ReportURL: p.ReportURL}
	request.Normalize()
	p.Notes, p.ReportURL = request.Notes, request.ReportURL
}

func (p WorkAssessmentPayload) Validate() []string {
	request := work.RecordAssessmentRequest{
		EngagementID: p.EngagementID, WorkID: p.WorkID, Outcome: p.Outcome,
		Score: p.Score, Notes: p.Notes, ReportURL: p.ReportURL,
	}
	return mergeFields(p.WorkActor.Validate(), request.Validate())
}

// WorkBackgroundCheckResultPayload is the payload of
// work-record-background-check-result.
type WorkBackgroundCheckResultPayload struct {
	WorkActor
	CheckType hiring.CheckType          `json:"check_type"`
	Outcome   applications.CheckOutcome `json:"outcome"`
	Notes     *applications.ResultNotes `json:"notes,omitempty"`
	ReportURL *profile.WebsiteURL       `json:"report_url,omitempty"`
}

func (p *WorkBackgroundCheckResultPayload) Normalize() {
	p.WorkActor.Normalize()
	request := work.RecordBackgroundCheckResultRequest{Notes: p.Notes, ReportURL: p.ReportURL}
	request.Normalize()
	p.Notes, p.ReportURL = request.Notes, request.ReportURL
}

func (p WorkBackgroundCheckResultPayload) Validate() []string {
	request := work.RecordBackgroundCheckResultRequest{
		EngagementID: p.EngagementID, WorkID: p.WorkID, CheckType: p.CheckType,
		Outcome: p.Outcome, Notes: p.Notes, ReportURL: p.ReportURL,
	}
	return mergeFields(p.WorkActor.Validate(), request.Validate())
}

// mergeFields joins two field lists, each of which names the engagement and
// work id fields it checks, without repeating one.
func mergeFields(first, second []string) []string {
	merged := append([]string{}, first...)
	for _, field := range second {
		if !slices.Contains(merged, field) {
			merged = append(merged, field)
		}
	}
	return merged
}

// AgencyPointerChangedKind is the event the agency's tenant enqueues for the
// Hub user's home tenant when it creates or deletes a Contact, which keeps
// one agency pointer per Contact (MKT-DAT-003).
const AgencyPointerChangedKind EventKind = "agency-pointer-changed"

// AgencyPointerAggregate versions agency-pointer-changed events by the
// Contact's pointer version. Its aggregate id is ContactAggregateID.
const AgencyPointerAggregate AggregateType = "agency_pointer"

// ContactAggregateID names the pair of an agency and a Hub user, which a
// Contact, its conversation, and the Hub user's pointer share:
// `<agency_org_did>:<hub_user_did>`.
func ContactAggregateID(agency orgs.OrgDID, hubUser hub.HubUserDID) string {
	return string(agency) + ":" + string(hubUser)
}

type AgencyPointerChangedPayload struct {
	AgencyOrgDID orgs.OrgDID    `json:"agency_org_did"`
	HubUserDID   hub.HubUserDID `json:"hub_user_did"`
	// Present is false when the Contact is gone.
	Present           bool                                 `json:"present"`
	HasConversation   bool                                 `json:"has_conversation,omitempty"`
	AgencyDisplayName string                               `json:"agency_display_name,omitempty"`
	AgencyDomain      orgs.OrgDomain                       `json:"agency_domain,omitempty"`
	LastActivityAt    *time.Time                           `json:"last_activity_at,omitempty"`
	ReadOnlyReason    *contacts.ConversationReadOnlyReason `json:"read_only_reason,omitempty"`
	Suggestions       []AgencyPointerSuggestion            `json:"suggestions,omitempty"`
	// AgencyMessageCount is how many messages the agency has sent since the
	// Contact was created. The Hub user's tenant adds the increase to its
	// unread count, so an event that a later one supersedes loses no message.
	AgencyMessageCount int32 `json:"agency_message_count,omitempty"`
	// AgencyMayWriteUntil and HubMayWriteUntil are nil for a side that may
	// not write (MKT-REQ-004).
	AgencyMayWriteUntil *time.Time `json:"agency_may_write_until,omitempty"`
	HubMayWriteUntil    *time.Time `json:"hub_may_write_until,omitempty"`
	// Request is the latest chat request between the two, never its note.
	Request *AgencyPointerRequest `json:"request,omitempty"`
	// NewAgencyRequest and RequestAcceptedByAgency each trigger an email to
	// the Hub user (MKT-REQ-010).
	NewAgencyRequest        bool `json:"new_agency_request,omitempty"`
	RequestAcceptedByAgency bool `json:"request_accepted_by_agency,omitempty"`
}

// AgencyPointerRequest is a chat request as the Hub user's pointer keeps it
// (MKT-DAT-003).
type AgencyPointerRequest struct {
	RequestNumber  contacts.ChatRequestNumber        `json:"request_number"`
	Direction      contacts.ChatRequestDirection     `json:"direction"`
	State          contacts.ChatRequestState         `json:"state"`
	ConsumerDomain orgs.OrgDomain                    `json:"consumer_domain"`
	OpeningNumber  openings.OpeningNumber            `json:"opening_number"`
	SentAt         time.Time                         `json:"sent_at"`
	AnsweredAt     *time.Time                        `json:"answered_at,omitempty"`
	DeclineScope   *contacts.ChatRequestDeclineScope `json:"decline_scope,omitempty"`
	BlockedUntil   *time.Time                        `json:"blocked_until,omitempty"`
}

func (r AgencyPointerRequest) Validate() []string {
	fields := []string{}
	if r.RequestNumber < 1 {
		fields = append(fields, "request.request_number")
	}
	if !contacts.IsChatRequestDirection(r.Direction) {
		fields = append(fields, "request.direction")
	}
	switch r.State {
	case contacts.ChatRequestPending, contacts.ChatRequestAccepted,
		contacts.ChatRequestDeclined, contacts.ChatRequestExpired:
	default:
		fields = append(fields, "request.state")
	}
	if !(contacts.OpeningSuggestion{
		ConsumerDomain: r.ConsumerDomain, OpeningNumber: r.OpeningNumber,
	}).Valid() {
		fields = append(fields, "request.opening")
	}
	declined := r.State == contacts.ChatRequestDeclined
	if declined != (r.DeclineScope != nil) ||
		(r.DeclineScope != nil && !contacts.IsChatRequestDeclineScope(*r.DeclineScope)) {
		fields = append(fields, "request.decline_scope")
	}
	if (r.BlockedUntil != nil) !=
		(r.DeclineScope != nil && *r.DeclineScope == contacts.DeclineSender) {
		fields = append(fields, "request.blocked_until")
	}
	return fields
}

// AgencyPointerSuggestion is an Opening the agency suggested in the
// conversation, as the pointer keeps it.
type AgencyPointerSuggestion struct {
	ConsumerDomain orgs.OrgDomain         `json:"consumer_domain"`
	OpeningNumber  openings.OpeningNumber `json:"opening_number"`
	SentAt         time.Time              `json:"sent_at"`
}

func (p AgencyPointerChangedPayload) Validate() []string {
	fields := []string{}
	if !orgs.IsOrgDID(p.AgencyOrgDID) {
		fields = append(fields, "agency_org_did")
	}
	if !hub.IsHubUserDID(p.HubUserDID) {
		fields = append(fields, "hub_user_did")
	}
	if p.AgencyMessageCount < 0 {
		fields = append(fields, "agency_message_count")
	}
	if p.Request != nil {
		fields = append(fields, p.Request.Validate()...)
	}
	return fields
}

// Chat request commands go from the Hub user's tenant to the agency's
// tenant, which is authoritative for requests and numbers them
// (MKT-DAT-005). Their aggregate id is ContactAggregateID.
const (
	HubChatRequestKind       CommandKind = "hub-chat-request"
	HubChatRequestAnswerKind CommandKind = "hub-chat-request-answer"
)

// HubChatRequestPayload is the payload of hub-chat-request: a Hub user asks
// an agency assigned to a published Opening to open the conversation
// (MKT-DAT-014).
type HubChatRequestPayload struct {
	AgencyOrgDID       orgs.OrgDID               `json:"agency_org_did"`
	HubUserDID         hub.HubUserDID            `json:"hub_user_did"`
	HubUserDisplayName common.DisplayName        `json:"hub_user_display_name"`
	HubUserHandle      hub.HubHandle             `json:"hub_user_handle"`
	ConsumerDomain     orgs.OrgDomain            `json:"consumer_domain"`
	OpeningNumber      openings.OpeningNumber    `json:"opening_number"`
	Note               *contacts.ChatRequestNote `json:"note,omitempty"`
	// WindowSeconds is the Hub tenant's conversation window (MKT-REQ-004).
	WindowSeconds int64 `json:"window_seconds"`
	// RequestsOff is the Hub user's "Agencies may send me chat requests"
	// off, which a Contact the request creates starts with.
	RequestsOff bool `json:"requests_off"`
}

func (p HubChatRequestPayload) Validate() []string {
	fields := []string{}
	if !orgs.IsOrgDID(p.AgencyOrgDID) {
		fields = append(fields, "agency_org_did")
	}
	fields = append(fields, hubUserFields(p.HubUserDID, p.HubUserDisplayName, p.HubUserHandle)...)
	if !(contacts.OpeningSuggestion{
		ConsumerDomain: p.ConsumerDomain, OpeningNumber: p.OpeningNumber,
	}).Valid() {
		fields = append(fields, "consumer_domain", "opening_number")
	}
	if p.Note != nil && (!contacts.IsChatRequestNote(*p.Note) ||
		*p.Note != contacts.NormalizeChatRequestNote(*p.Note)) {
		fields = append(fields, "note")
	}
	if p.WindowSeconds < 1 {
		fields = append(fields, "window_seconds")
	}
	return fields
}

// HubChatRequestResult is the stored 200 result of hub-chat-request.
type HubChatRequestResult struct {
	Request AgencyPointerRequest `json:"request"`
}

func (r HubChatRequestResult) Validate() []string {
	fields := r.Request.Validate()
	if r.Request.Direction != contacts.ToAgency {
		fields = append(fields, "request.direction")
	}
	return fields
}

// HubChatRequestAnswerPayload is the payload of hub-chat-request-answer: the
// Hub user accepts or declines an agency's request. Scope is set exactly when
// declining.
type HubChatRequestAnswerPayload struct {
	AgencyOrgDID       orgs.OrgDID                       `json:"agency_org_did"`
	RequestNumber      contacts.ChatRequestNumber        `json:"request_number"`
	HubUserDID         hub.HubUserDID                    `json:"hub_user_did"`
	HubUserDisplayName common.DisplayName                `json:"hub_user_display_name"`
	HubUserHandle      hub.HubHandle                     `json:"hub_user_handle"`
	Accept             bool                              `json:"accept"`
	Scope              *contacts.ChatRequestDeclineScope `json:"scope,omitempty"`
	WindowSeconds      int64                             `json:"window_seconds"`
}

func (p HubChatRequestAnswerPayload) Validate() []string {
	fields := []string{}
	if !orgs.IsOrgDID(p.AgencyOrgDID) {
		fields = append(fields, "agency_org_did")
	}
	if p.RequestNumber < 1 {
		fields = append(fields, "request_number")
	}
	fields = append(fields, hubUserFields(p.HubUserDID, p.HubUserDisplayName, p.HubUserHandle)...)
	if p.Accept == (p.Scope != nil) ||
		(p.Scope != nil && !contacts.IsChatRequestDeclineScope(*p.Scope)) {
		fields = append(fields, "scope")
	}
	if p.WindowSeconds < 1 {
		fields = append(fields, "window_seconds")
	}
	return fields
}

func hubUserFields(did hub.HubUserDID, name common.DisplayName, handle hub.HubHandle) []string {
	fields := []string{}
	if !hub.IsHubUserDID(did) {
		fields = append(fields, "hub_user_did")
	}
	if !common.IsDisplayName(name) {
		fields = append(fields, "hub_user_display_name")
	}
	if !hub.IsHubHandle(handle) {
		fields = append(fields, "hub_user_handle")
	}
	return fields
}

// Conversation commands go from the Hub user's tenant to the agency's
// tenant. Their aggregate id is ContactAggregateID.
const (
	HubConversationReplyKind         CommandKind = "hub-conversation-reply"
	HubConversationMessageDeleteKind CommandKind = "hub-conversation-message-delete"
)

type HubConversationReplyPayload struct {
	AgencyOrgDID orgs.OrgDID    `json:"agency_org_did"`
	HubUserDID   hub.HubUserDID `json:"hub_user_did"`
	// HubUserDisplayName and HubUserHandle are the Hub user's name and handle
	// now, which the agency records (MKT-CNV-001).
	HubUserDisplayName common.DisplayName   `json:"hub_user_display_name"`
	HubUserHandle      hub.HubHandle        `json:"hub_user_handle"`
	Text               contacts.MessageText `json:"text"`
	// WindowSeconds is the Hub tenant's conversation window (MKT-REQ-004).
	WindowSeconds int64 `json:"window_seconds"`
}

func (p HubConversationReplyPayload) Validate() []string {
	fields := []string{}
	if !orgs.IsOrgDID(p.AgencyOrgDID) {
		fields = append(fields, "agency_org_did")
	}
	if !hub.IsHubUserDID(p.HubUserDID) {
		fields = append(fields, "hub_user_did")
	}
	if !common.IsDisplayName(p.HubUserDisplayName) {
		fields = append(fields, "hub_user_display_name")
	}
	if !hub.IsHubHandle(p.HubUserHandle) {
		fields = append(fields, "hub_user_handle")
	}
	if !contacts.IsMessageText(p.Text) {
		fields = append(fields, "text")
	}
	if p.WindowSeconds < 1 {
		fields = append(fields, "window_seconds")
	}
	return fields
}

// HubConversationMessageDeletePayload is the payload of
// hub-conversation-message-delete: the Hub user deletes the text of one of
// their own text messages (MKT-CNV-007). It never carries the text, which
// only the Hub user's tenant records. The stored 200 result is the stub.
type HubConversationMessageDeletePayload struct {
	AgencyOrgDID  orgs.OrgDID            `json:"agency_org_did"`
	HubUserDID    hub.HubUserDID         `json:"hub_user_did"`
	MessageNumber contacts.MessageNumber `json:"message_number"`
}

func (p HubConversationMessageDeletePayload) Validate() []string {
	fields := []string{}
	if !orgs.IsOrgDID(p.AgencyOrgDID) {
		fields = append(fields, "agency_org_did")
	}
	if !hub.IsHubUserDID(p.HubUserDID) {
		fields = append(fields, "hub_user_did")
	}
	if p.MessageNumber < 1 {
		fields = append(fields, "message_number")
	}
	return fields
}

// AgencyMessageDeletedKind is the event the agency's tenant enqueues for the
// Hub user's home tenant when an agency user deletes one of the agency's text
// messages (MKT-CNV-007). It never carries the text.
const AgencyMessageDeletedKind EventKind = "agency-message-deleted"

// AgencyMessageAggregate versions agency-message-deleted events; a message
// is deleted once, so the version is always 1. Its aggregate id is
// `<agency_org_did>:<hub_user_did>:<message_number>`.
const AgencyMessageAggregate AggregateType = "agency_message"

func AgencyMessageAggregateID(agency orgs.OrgDID, hubUser hub.HubUserDID, number contacts.MessageNumber) string {
	return ContactAggregateID(agency, hubUser) + ":" + strconv.Itoa(int(number))
}

type AgencyMessageDeletedPayload struct {
	AgencyOrgDID  orgs.OrgDID            `json:"agency_org_did"`
	HubUserDID    hub.HubUserDID         `json:"hub_user_did"`
	AgencyDomain  orgs.OrgDomain         `json:"agency_domain"`
	MessageNumber contacts.MessageNumber `json:"message_number"`
}

func (p AgencyMessageDeletedPayload) Validate() []string {
	fields := []string{}
	if !orgs.IsOrgDID(p.AgencyOrgDID) {
		fields = append(fields, "agency_org_did")
	}
	if !hub.IsHubUserDID(p.HubUserDID) {
		fields = append(fields, "hub_user_did")
	}
	if !orgs.IsOrgDomain(p.AgencyDomain) {
		fields = append(fields, "agency_domain")
	}
	if p.MessageNumber < 1 {
		fields = append(fields, "message_number")
	}
	return fields
}

// MeshReadConversationRequest reads one page of the conversation, or with
// MessageNumber only that message.
type MeshReadConversationRequest struct {
	HubUserDID    hub.HubUserDID          `json:"hub_user_did"`
	AgencyOrgDID  orgs.OrgDID             `json:"agency_org_did"`
	MessageNumber *contacts.MessageNumber `json:"message_number,omitempty"`
	PaginationKey *common.PaginationKey   `json:"pagination_key,omitempty"`
	Limit         *int32                  `json:"limit,omitempty"`
}

func (r *MeshReadConversationRequest) Normalize() {}

func (r MeshReadConversationRequest) EffectiveLimit() int32 {
	if r.Limit == nil {
		return contacts.DefaultPage
	}
	return *r.Limit
}

func (r MeshReadConversationRequest) Validate() []string {
	fields := []string{}
	if r.PaginationKey != nil && !common.IsPaginationKey(*r.PaginationKey) {
		fields = append(fields, "pagination_key")
	}
	if r.Limit != nil && (*r.Limit < 1 || *r.Limit > contacts.MaxPage) {
		fields = append(fields, "limit")
	}
	if !hub.IsHubUserDID(r.HubUserDID) {
		fields = append(fields, "hub_user_did")
	}
	if !orgs.IsOrgDID(r.AgencyOrgDID) {
		fields = append(fields, "agency_org_did")
	}
	if r.MessageNumber != nil && *r.MessageNumber < 1 {
		fields = append(fields, "message_number")
	}
	return fields
}

// MeshReadConversationResponse is one page of a conversation as the Hub
// user reads it. Agency messages name the agency, never the agency user; no
// agency-side unread state is carried.
type MeshReadConversationResponse struct {
	ReadOnlyReason      *contacts.ConversationReadOnlyReason `json:"read_only_reason,omitempty"`
	AgencyMayWriteUntil *time.Time                           `json:"agency_may_write_until,omitempty"`
	HubMayWriteUntil    *time.Time                           `json:"hub_may_write_until,omitempty"`
	// PendingRequestNote is the note of a pending chat request between the
	// two.
	PendingRequestNote *contacts.ChatRequestNote      `json:"pending_request_note,omitempty"`
	Messages           []contacts.ConversationMessage `json:"messages"`
	NextPaginationKey  *common.PaginationKey          `json:"next_pagination_key,omitempty"`
}

// HubAccountDeletedKind is the deletion notice a Hub user's home tenant sends
// an agency Org: the account does not exist, so the agency's tenant deletes
// its notes on that person (MKT-DAT-012, MKT-DAT-013). The origin is the Hub
// user.
const HubAccountDeletedKind EventKind = "hub-account-deleted"

// HubAccountAggregate versions hub-account-deleted events; the account is
// deleted once, so the version is always 1. Its aggregate id is the Hub user
// DID.
const HubAccountAggregate AggregateType = "hub_account"

type HubAccountDeletedPayload struct {
	HubUserDID hub.HubUserDID `json:"hub_user_did"`
}

func (p HubAccountDeletedPayload) Validate() []string {
	if !hub.IsHubUserDID(p.HubUserDID) {
		return []string{"hub_user_did"}
	}
	return []string{}
}

// HubAgencyRequestsChangedKind carries the Hub user's "Agencies may send me
// chat requests" state to the agency Org of a pointer, which stores it on the Contact
// (MKT-DAT-006). The origin is the Hub user.
const HubAgencyRequestsChangedKind EventKind = "hub-agency-requests-changed"

// AgencyContactRequestsAggregate versions hub-agency-requests-changed events
// by the setting's version. Its aggregate id is ContactAggregateID; a Contact
// created again for the pair starts with the state its creation read.
const AgencyContactRequestsAggregate AggregateType = "agency_contact_requests"

type HubAgencyRequestsChangedPayload struct {
	AgencyOrgDID orgs.OrgDID    `json:"agency_org_did"`
	HubUserDID   hub.HubUserDID `json:"hub_user_did"`
	RequestsOff  bool           `json:"requests_off"`
}

func (p HubAgencyRequestsChangedPayload) Validate() []string {
	fields := []string{}
	if !orgs.IsOrgDID(p.AgencyOrgDID) {
		fields = append(fields, "agency_org_did")
	}
	if !hub.IsHubUserDID(p.HubUserDID) {
		fields = append(fields, "hub_user_did")
	}
	return fields
}
