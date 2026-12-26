package auth

import (
	"strings"
	"time"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/orgs"
)

type OrgSignupToken common.OpaqueToken

// OrgTermsVersion names the Org terms a new Org accepts. Changing the terms
// text means a new CurrentTermsVersion.
type OrgTermsVersion string

const CurrentTermsVersion OrgTermsVersion = "2026-10-16-placeholder"

type RequestSignupRequest struct {
	EmailAddress      common.EmailAddress `json:"email_address"`
	PreferredLanguage orgs.FrontendLocale `json:"preferred_language"`
	DataCountry       common.CountryCode  `json:"data_country"`
}

func (r *RequestSignupRequest) Normalize() {
	r.EmailAddress = common.NormalizeEmailAddress(r.EmailAddress)
}

// Validate also requires the address's domain to be a claimable Org domain,
// since that domain is what the signup claims.
func (r RequestSignupRequest) Validate() []string {
	fields := make([]string, 0, 3)
	if !common.IsEmailAddress(r.EmailAddress) ||
		!orgs.IsOrgDomain(r.Domain()) {
		fields = append(fields, "email_address")
	}
	if !orgs.IsFrontendLocale(r.PreferredLanguage) {
		fields = append(fields, "preferred_language")
	}
	if !common.IsCountryCode(r.DataCountry) {
		fields = append(fields, "data_country")
	}
	return fields
}

// Domain is the domain the signup claims: the email address's domain.
func (r RequestSignupRequest) Domain() orgs.OrgDomain {
	address := string(r.EmailAddress)
	return orgs.OrgDomain(address[strings.LastIndexByte(address, '@')+1:])
}

type GetSignupDetailsRequest struct {
	SignupToken OrgSignupToken `json:"signup_token"`
}

func (r *GetSignupDetailsRequest) Normalize() {}

func (r GetSignupDetailsRequest) Validate() []string {
	if !common.IsOpaqueToken(string(r.SignupToken)) {
		return []string{"signup_token"}
	}
	return []string{}
}

type SignupDetailsResponse struct {
	Domain         orgs.OrgDomain `json:"domain"`
	DNSRecordName  string         `json:"dns_record_name"`
	DNSRecordValue string         `json:"dns_record_value"`
	ExpiresAt      time.Time      `json:"expires_at"`
}

type CompleteSignupRequest struct {
	SignupToken    OrgSignupToken     `json:"signup_token"`
	OrgDisplayName common.DisplayName `json:"org_display_name"`
	// AcceptedTermsVersion must be CurrentTermsVersion.
	AcceptedTermsVersion OrgTermsVersion    `json:"accepted_terms_version"`
	Password             common.NewPassword `json:"password"`
}

func (r *CompleteSignupRequest) Normalize() {
	r.OrgDisplayName = common.NormalizeDisplayName(r.OrgDisplayName)
}

func (r CompleteSignupRequest) Validate() []string {
	fields := make([]string, 0, 4)
	if !common.IsOpaqueToken(string(r.SignupToken)) {
		fields = append(fields, "signup_token")
	}
	if !common.IsDisplayName(r.OrgDisplayName) {
		fields = append(fields, "org_display_name")
	}
	if r.AcceptedTermsVersion != CurrentTermsVersion {
		fields = append(fields, "accepted_terms_version")
	}
	if !common.IsNewPassword(r.Password) {
		fields = append(fields, "password")
	}
	return fields
}

type CompleteSignupResponse struct {
	Domain orgs.OrgDomain `json:"domain"`
}

type SignupCompletionPendingResponse struct {
	OperationID string `json:"operation_id"`
}
