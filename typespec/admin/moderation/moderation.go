// Package moderation holds the Admin API wire types of moderation cases and
// decisions.
package moderation

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/orgs"
)

type ModerationCaseID string

// IsModerationCaseID accepts a UUID of any version and case.
func IsModerationCaseID(value ModerationCaseID) bool {
	text := string(value)
	if len(text) != 36 {
		return false
	}
	for index, character := range text {
		switch index {
		case 8, 13, 18, 23:
			if character != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", character) {
				return false
			}
		}
	}
	return true
}

const MaxReferenceLength = 2048

// ModerationReference is a Hub URL of an item, a handle or active alias, or an
// Org domain (MOD-CAS-006).
type ModerationReference string

type CaseState string

const (
	CaseOpen   CaseState = "open"
	CaseClosed CaseState = "closed"
)

func IsCaseState(value CaseState) bool {
	return value == CaseOpen || value == CaseClosed
}

type Status string

const (
	StatusVisible   Status = "visible"
	StatusHidden    Status = "hidden"
	StatusDeleted   Status = "deleted"
	StatusSuspended Status = "suspended"
)

func IsStatus(value Status) bool {
	switch value {
	case StatusVisible, StatusHidden, StatusDeleted, StatusSuspended:
		return true
	}
	return false
}

type Action string

const (
	ActionDismissReports Action = "dismiss_reports"
	ActionHide           Action = "hide"
	ActionRestore        Action = "restore"
	ActionDelete         Action = "delete"
	ActionSuspend        Action = "suspend"
	ActionReinstate      Action = "reinstate"
)

func IsAction(value Action) bool {
	switch value {
	case ActionDismissReports, ActionHide, ActionRestore, ActionDelete,
		ActionSuspend, ActionReinstate:
		return true
	}
	return false
}

type ReportState string

const (
	ReportOpen      ReportState = "open"
	ReportDismissed ReportState = "dismissed"
	ReportActioned  ReportState = "actioned"
)

type CaseAccountState string

const (
	AccountActive         CaseAccountState = "active"
	AccountDisabled       CaseAccountState = "disabled"
	AccountSuspended      CaseAccountState = "suspended"
	AccountAdminSuspended CaseAccountState = "admin_suspended"
)

// CaseTarget is enough of the target for a list row.
type CaseTarget struct {
	Handle  *hub.HubHandle  `json:"handle,omitempty"`
	Domain  *orgs.OrgDomain `json:"domain,omitempty"`
	Title   *string         `json:"title,omitempty"`
	Excerpt *string         `json:"excerpt,omitempty"`
}

type ModerationCase struct {
	CaseID         ModerationCaseID              `json:"case_id"`
	Version        int32                         `json:"version"`
	State          CaseState                     `json:"state"`
	Status         Status                        `json:"status"`
	TargetType     common.ModerationTargetType   `json:"target_type"`
	Target         CaseTarget                    `json:"target"`
	OpenReports    int32                         `json:"open_reports"`
	TotalReports   int32                         `json:"total_reports"`
	ReasonCodes    []common.ModerationReasonCode `json:"reason_codes"`
	CreatedAt      time.Time                     `json:"created_at"`
	LastActivityAt time.Time                     `json:"last_activity_at"`
}

// CaseContent is the words of reported content as they are now (MOD-CAS-004).
// Images is never null.
type CaseContent struct {
	WordsRemoved bool                    `json:"words_removed"`
	Title        *string                 `json:"title,omitempty"`
	Body         *string                 `json:"body,omitempty"`
	Tags         []common.OpeningTagOID  `json:"tags,omitempty"`
	Images       []hubposts.ArticleImage `json:"images"`
	Opening      *common.OpeningContent  `json:"opening,omitempty"`
	CreatedAt    *time.Time              `json:"created_at,omitempty"`
}

type CaseAccount struct {
	Handle      *hub.HubHandle   `json:"handle,omitempty"`
	Domain      *orgs.OrgDomain  `json:"domain,omitempty"`
	DisplayName string           `json:"display_name"`
	PictureURL  *string          `json:"picture_url,omitempty"`
	State       CaseAccountState `json:"state"`
	Plan        string           `json:"plan"`
}

type ModerationDecision struct {
	DecisionID     string                         `json:"decision_id"`
	Action         Action                         `json:"action"`
	ReasonCode     *common.ModerationReasonCode   `json:"reason_code,omitempty"`
	AuthorText     *common.ModerationAuthorText   `json:"author_text,omitempty"`
	InternalNote   *common.ModerationInternalNote `json:"internal_note,omitempty"`
	Notify         bool                           `json:"notify"`
	DecidedByEmail common.EmailAddress            `json:"decided_by_email"`
	DecidedAt      time.Time                      `json:"decided_at"`
}

type ModerationReport struct {
	ReportID       string                       `json:"report_id"`
	ReasonCode     common.ModerationReasonCode  `json:"reason_code"`
	Note           *common.ModerationReportNote `json:"note,omitempty"`
	ReporterHandle hub.HubHandle                `json:"reporter_handle"`
	State          ReportState                  `json:"state"`
	CreatedAt      time.Time                    `json:"created_at"`
}

const (
	DefaultLimit = 20
	MaxLimit     = 50
)

func effectiveLimit(limit *int32) int32 {
	if limit == nil {
		return DefaultLimit
	}
	return *limit
}

func validPage(key *common.PaginationKey, limit *int32) []string {
	fields := []string{}
	if key != nil && !common.IsPaginationKey(*key) {
		fields = append(fields, "pagination_key")
	}
	if limit != nil && (*limit < 1 || *limit > MaxLimit) {
		fields = append(fields, "limit")
	}
	return fields
}

type ListModerationCasesRequest struct {
	State         *CaseState                   `json:"state,omitempty"`
	TargetType    *common.ModerationTargetType `json:"target_type,omitempty"`
	ReasonCode    *common.ModerationReasonCode `json:"reason_code,omitempty"`
	Status        *Status                      `json:"status,omitempty"`
	Limit         *int32                       `json:"limit,omitempty"`
	PaginationKey *common.PaginationKey        `json:"pagination_key,omitempty"`
}

func (r *ListModerationCasesRequest) Normalize() {}

func (r ListModerationCasesRequest) EffectiveLimit() int32 {
	return effectiveLimit(r.Limit)
}

func (r ListModerationCasesRequest) Validate() []string {
	fields := []string{}
	if r.State != nil && !IsCaseState(*r.State) {
		fields = append(fields, "state")
	}
	if r.TargetType != nil && !common.IsModerationTargetType(*r.TargetType) {
		fields = append(fields, "target_type")
	}
	if r.ReasonCode != nil &&
		!common.IsModerationReasonCodeForm(*r.ReasonCode) {
		fields = append(fields, "reason_code")
	}
	if r.Status != nil && !IsStatus(*r.Status) {
		fields = append(fields, "status")
	}
	return append(fields, validPage(r.PaginationKey, r.Limit)...)
}

type ListModerationCasesResponse struct {
	Cases             []ModerationCase      `json:"cases"`
	NextPaginationKey *common.PaginationKey `json:"next_pagination_key,omitempty"`
}

type CountModerationCasesRequest struct{}

func (r *CountModerationCasesRequest) Normalize() {}

func (r CountModerationCasesRequest) Validate() []string { return []string{} }

// CountModerationCasesResponse counts the open cases (MOD-CAS-003).
type CountModerationCasesResponse struct {
	Total   int32 `json:"total"`
	Post    int32 `json:"post"`
	Reply   int32 `json:"reply"`
	Article int32 `json:"article"`
	Opening int32 `json:"opening"`
	HubUser int32 `json:"hub_user"`
	Org     int32 `json:"org"`
}

type GetModerationCaseRequest struct {
	CaseID        ModerationCaseID      `json:"case_id"`
	Limit         *int32                `json:"limit,omitempty"`
	PaginationKey *common.PaginationKey `json:"pagination_key,omitempty"`
}

func (r *GetModerationCaseRequest) Normalize() {}

func (r GetModerationCaseRequest) EffectiveLimit() int32 {
	return effectiveLimit(r.Limit)
}

func (r GetModerationCaseRequest) Validate() []string {
	fields := []string{}
	if !IsModerationCaseID(r.CaseID) {
		fields = append(fields, "case_id")
	}
	return append(fields, validPage(r.PaginationKey, r.Limit)...)
}

// GetModerationCaseResponse has Content for content and Account for an account.
// Its arrays are never null.
type GetModerationCaseResponse struct {
	ModerationCase
	Content           *CaseContent          `json:"content,omitempty"`
	Account           *CaseAccount          `json:"account,omitempty"`
	Decisions         []ModerationDecision  `json:"decisions"`
	Reports           []ModerationReport    `json:"reports"`
	AllowedActions    []Action              `json:"allowed_actions"`
	NextPaginationKey *common.PaginationKey `json:"next_pagination_key,omitempty"`
}

type OpenModerationCaseRequest struct {
	Reference ModerationReference `json:"reference"`
}

func (r *OpenModerationCaseRequest) Normalize() {
	r.Reference = ModerationReference(strings.TrimSpace(string(r.Reference)))
}

func (r OpenModerationCaseRequest) Validate() []string {
	length := utf8.RuneCountInString(
		strings.TrimSpace(string(r.Reference)),
	)
	if length < 1 || length > MaxReferenceLength ||
		strings.ContainsRune(string(r.Reference), 0) {
		return []string{"reference"}
	}
	return []string{}
}

func trimmedInternalNote(
	note *common.ModerationInternalNote,
) *common.ModerationInternalNote {
	if note == nil {
		return nil
	}
	trimmed := common.ModerationInternalNote(
		strings.TrimSpace(string(*note)),
	)
	return &trimmed
}

func validCaseVersion(id ModerationCaseID, version int32,
	note *common.ModerationInternalNote) []string {
	fields := []string{}
	if !IsModerationCaseID(id) {
		fields = append(fields, "case_id")
	}
	if version < 1 {
		fields = append(fields, "version")
	}
	if note != nil && !common.IsModerationInternalNote(*note) {
		fields = append(fields, "internal_note")
	}
	return fields
}

type DismissModerationReportsRequest struct {
	CaseID       ModerationCaseID               `json:"case_id"`
	Version      int32                          `json:"version"`
	InternalNote *common.ModerationInternalNote `json:"internal_note,omitempty"`
}

func (r *DismissModerationReportsRequest) Normalize() {
	r.InternalNote = trimmedInternalNote(r.InternalNote)
}

func (r DismissModerationReportsRequest) Validate() []string {
	return validCaseVersion(r.CaseID, r.Version, r.InternalNote)
}

// ModerationDecisionRequest is the body of hide-content, delete-content, and
// suspend-account.
type ModerationDecisionRequest struct {
	CaseID       ModerationCaseID               `json:"case_id"`
	Version      int32                          `json:"version"`
	ReasonCode   common.ModerationReasonCode    `json:"reason_code"`
	AuthorText   *common.ModerationAuthorText   `json:"author_text,omitempty"`
	InternalNote *common.ModerationInternalNote `json:"internal_note,omitempty"`
	Notify       bool                           `json:"notify,omitempty"`
}

func (r *ModerationDecisionRequest) Normalize() {
	if r.AuthorText != nil {
		text := common.ModerationAuthorText(
			strings.TrimSpace(string(*r.AuthorText)),
		)
		r.AuthorText = &text
	}
	r.InternalNote = trimmedInternalNote(r.InternalNote)
}

func (r ModerationDecisionRequest) Validate() []string {
	fields := validCaseVersion(r.CaseID, r.Version, r.InternalNote)
	if !common.IsModerationDecisionReasonCode(r.ReasonCode) {
		fields = append(fields, "reason_code")
	}
	if (r.AuthorText == nil && r.ReasonCode == common.ReasonOther) ||
		(r.AuthorText != nil && !common.IsModerationAuthorText(*r.AuthorText)) {
		fields = append(fields, "author_text")
	}
	return fields
}

// ModerationReversalRequest is the body of restore-content and
// reinstate-account.
type ModerationReversalRequest struct {
	CaseID       ModerationCaseID               `json:"case_id"`
	Version      int32                          `json:"version"`
	InternalNote *common.ModerationInternalNote `json:"internal_note,omitempty"`
	Notify       bool                           `json:"notify,omitempty"`
}

func (r *ModerationReversalRequest) Normalize() {
	r.InternalNote = trimmedInternalNote(r.InternalNote)
}

func (r ModerationReversalRequest) Validate() []string {
	return validCaseVersion(r.CaseID, r.Version, r.InternalNote)
}
