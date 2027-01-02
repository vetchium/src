package orgs

import (
	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/problem"
)

var DomainUnknownError = problem.Details{
	Type:   "vetchium-problem-details/org-domain-unknown",
	Title:  "Unknown Org domain",
	Status: 404,
	Detail: "No Org signs in with this domain",
}

var InvalidCredentialsError = problem.Details{
	Type:   "vetchium-problem-details/org-invalid-credentials",
	Title:  "Invalid Org credentials",
	Status: 401,
	Detail: "The supplied credentials are invalid",
}

var IncorrectPasswordError = problem.Details{
	Type:   "vetchium-problem-details/org-incorrect-password",
	Title:  "Incorrect password",
	Status: 422,
	Detail: "The password did not verify for the authenticated Org user",
}

var OrgUserDisabledError = problem.Details{
	Type:   "vetchium-problem-details/org-user-disabled",
	Title:  "Org user disabled",
	Status: 403,
	Detail: "The Org user is disabled",
}

var AuthenticationRequiredError = problem.Details{
	Type:   "vetchium-problem-details/org-authentication-required",
	Title:  "Org authentication required",
	Status: 401,
	Detail: "A valid Org bearer session is required",
}

var InvalidLoginChallengeError = problem.Details{
	Type:   "vetchium-problem-details/org-invalid-login-challenge",
	Title:  "Invalid Org login challenge",
	Status: 401,
	Detail: "Login challenge is invalid, expired, or consumed",
}

var IncorrectTOTPCodeError = problem.Details{
	Type:   "vetchium-problem-details/org-incorrect-totp-code",
	Title:  "Incorrect TOTP code",
	Status: 422,
	Detail: "The TOTP code did not verify",
}

var InvalidPasswordResetTokenError = problem.Details{
	Type:   "vetchium-problem-details/org-invalid-password-reset-token",
	Title:  "Invalid password reset token",
	Status: 401,
	Detail: "Password reset token is invalid, expired, consumed, or no longer eligible",
}

var PermissionRequiredError = problem.Details{
	Type:   "vetchium-problem-details/org-permission-required",
	Title:  "Org permission required",
	Status: 403,
	Detail: "The Org user lacks the permission this operation requires",
}

var RecentAuthenticationRequiredError = problem.Details{
	Type:   "vetchium-problem-details/org-recent-authentication-required",
	Title:  "Recent authentication required",
	Status: 401,
	Detail: "Full authentication must have completed within the preceding five minutes",
}

var AdminSuspendedError = problem.Details{
	Type:   "vetchium-problem-details/org-admin-suspended",
	Title:  "Org suspended by Vetchium",
	Status: 403,
	Detail: "Vetchium suspended the Org",
}

// AdminSuspendedDetails is AdminSuspendedError with why (MOD-ORG-002).
type AdminSuspendedDetails struct {
	problem.Details
	ReasonCode *common.ModerationReasonCode `json:"reason_code,omitempty"`
	AuthorText *common.ModerationAuthorText `json:"author_text,omitempty"`
}
