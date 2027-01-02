package common

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// ModerationReasonCode is the permanent code of why a report or a decision was
// made (MOD-RSN-001). Never rename, reuse, or remove one.
type ModerationReasonCode string

const (
	ReasonSpam                 ModerationReasonCode = "V101"
	ReasonScamOrFraud          ModerationReasonCode = "V102"
	ReasonFalseInformation     ModerationReasonCode = "V103"
	ReasonImpersonation        ModerationReasonCode = "V104"
	ReasonHarassmentOrHate     ModerationReasonCode = "V201"
	ReasonViolenceOrThreats    ModerationReasonCode = "V202"
	ReasonSexualContent        ModerationReasonCode = "V203"
	ReasonDiscrimination       ModerationReasonCode = "V204"
	ReasonPrivateData          ModerationReasonCode = "V205"
	ReasonPoliticalContent     ModerationReasonCode = "V301"
	ReasonOffTopic             ModerationReasonCode = "V302"
	ReasonRepeatedViolations   ModerationReasonCode = "V303"
	ReasonIllegalContent       ModerationReasonCode = "V401"
	ReasonAuthorityOrder       ModerationReasonCode = "V402"
	ReasonCopyrightOrTrademark ModerationReasonCode = "V403"
	ReasonOther                ModerationReasonCode = "V901"
)

var moderationReasonCodes = []ModerationReasonCode{
	ReasonSpam, ReasonScamOrFraud, ReasonFalseInformation, ReasonImpersonation,
	ReasonHarassmentOrHate, ReasonViolenceOrThreats, ReasonSexualContent,
	ReasonDiscrimination, ReasonPrivateData, ReasonPoliticalContent,
	ReasonOffTopic, ReasonRepeatedViolations, ReasonIllegalContent,
	ReasonAuthorityOrder, ReasonCopyrightOrTrademark, ReasonOther,
}

// ModerationReasonCodes returns every code of the catalog, by group.
func ModerationReasonCodes() []ModerationReasonCode {
	return slices.Clone(moderationReasonCodes)
}

// ModerationReportReasonCodes returns the codes a reporter can use.
func ModerationReportReasonCodes() []ModerationReasonCode {
	return slices.DeleteFunc(ModerationReasonCodes(),
		func(code ModerationReasonCode) bool {
			return !IsModerationReportReasonCode(code)
		})
}

var moderationReasonCodePattern = regexp.MustCompile(`^V[0-9]{3}$`)

// IsModerationReasonCodeForm checks only the form, which is all that a response,
// a filter, or the database holds to (MOD-RSN-004).
func IsModerationReasonCodeForm(code ModerationReasonCode) bool {
	return moderationReasonCodePattern.MatchString(string(code))
}

// IsModerationDecisionReasonCode reports a code of the catalog.
func IsModerationDecisionReasonCode(code ModerationReasonCode) bool {
	return slices.Contains(moderationReasonCodes, code)
}

// IsModerationReportReasonCode reports a code a reporter can use.
func IsModerationReportReasonCode(code ModerationReasonCode) bool {
	return IsModerationDecisionReasonCode(code) &&
		code != ReasonRepeatedViolations && code != ReasonAuthorityOrder
}

type ModerationReasonGroup string

const (
	ReasonGroupSpamAndDeception ModerationReasonGroup = "spam_and_deception"
	ReasonGroupHarmToPeople     ModerationReasonGroup = "harm_to_people"
	ReasonGroupPlatformRules    ModerationReasonGroup = "platform_rules"
	ReasonGroupLegal            ModerationReasonGroup = "legal"
	ReasonGroupOther            ModerationReasonGroup = "other"
)

// ModerationReasonGroupOf names the group of a code by its first digit. It is
// false for a code of a group this version does not know.
func ModerationReasonGroupOf(
	code ModerationReasonCode,
) (ModerationReasonGroup, bool) {
	if !IsModerationReasonCodeForm(code) {
		return "", false
	}
	switch code[1] {
	case '1':
		return ReasonGroupSpamAndDeception, true
	case '2':
		return ReasonGroupHarmToPeople, true
	case '3':
		return ReasonGroupPlatformRules, true
	case '4':
		return ReasonGroupLegal, true
	case '9':
		return ReasonGroupOther, true
	}
	return "", false
}

type ModerationTargetType string

const (
	ModerationTargetPost    ModerationTargetType = "post"
	ModerationTargetReply   ModerationTargetType = "reply"
	ModerationTargetArticle ModerationTargetType = "article"
	ModerationTargetOpening ModerationTargetType = "opening"
	ModerationTargetHubUser ModerationTargetType = "hub_user"
	ModerationTargetOrg     ModerationTargetType = "org"
)

func IsModerationTargetType(value ModerationTargetType) bool {
	switch value {
	case ModerationTargetPost, ModerationTargetReply, ModerationTargetArticle,
		ModerationTargetOpening, ModerationTargetHubUser, ModerationTargetOrg:
		return true
	}
	return false
}

const (
	MaxModerationReportNoteLength   = 1000
	MaxModerationAuthorTextLength   = 1000
	MaxModerationInternalNoteLength = 2000
)

// ModerationReportNote, ModerationAuthorText, and ModerationInternalNote are
// trimmed text without U+0000, which PostgreSQL text cannot hold.
type ModerationReportNote string
type ModerationAuthorText string
type ModerationInternalNote string

func IsModerationReportNote(value ModerationReportNote) bool {
	return isModerationText(string(value), MaxModerationReportNoteLength)
}

func IsModerationAuthorText(value ModerationAuthorText) bool {
	return isModerationText(string(value), MaxModerationAuthorTextLength)
}

func IsModerationInternalNote(value ModerationInternalNote) bool {
	return isModerationText(string(value), MaxModerationInternalNoteLength)
}

func isModerationText(value string, max int) bool {
	text := strings.TrimSpace(value)
	length := utf8.RuneCountInString(text)
	return length >= 1 && length <= max && !strings.ContainsRune(text, 0) &&
		utf8.ValidString(text)
}

// ModerationLabel is what the author of hidden content, or a suspended account,
// is told (MOD-PST-006).
type ModerationLabel struct {
	ReasonCode ModerationReasonCode  `json:"reason_code"`
	AuthorText *ModerationAuthorText `json:"author_text,omitempty"`
	DecidedAt  time.Time             `json:"decided_at"`
}
