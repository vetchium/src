package hub

import (
	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/problem"
)

var SignupDomainNotAllowedError = problem.Details{
	Type:   "vetchium-problem-details/hub-signup-domain-not-allowed",
	Title:  "Hub signup domain not allowed",
	Status: 403,
	Detail: "This tenant does not allow Hub signup with that email domain",
}

var InvalidSignupTokenError = problem.Details{
	Type:   "vetchium-problem-details/hub-invalid-signup-token",
	Title:  "Invalid Hub signup token",
	Status: 401,
	Detail: "Signup token is invalid, expired, consumed, or no longer eligible",
}

var SignupUnavailableError = problem.Details{
	Type:   "vetchium-problem-details/hub-signup-unavailable",
	Title:  "Hub signup unavailable",
	Status: 403,
	Detail: "This location is not accepting signup for your country. Choose another location or try again later.",
}

// HubAccountHomedElsewhereDetails.
type HubAccountHomedElsewhereDetails struct {
	problem.Details
	DataCountry common.CountryCode `json:"data_country"`
	Location    string             `json:"location"`
}

func HubAccountHomedElsewhereError(
	dataCountry common.CountryCode, location string,
) HubAccountHomedElsewhereDetails {
	return HubAccountHomedElsewhereDetails{
		Details: problem.Details{
			Type:   "vetchium-problem-details/hub-account-homed-elsewhere",
			Title:  "Hub account stored in another location",
			Status: 409,
			Detail: "This email address has a Hub account in another location",
		},
		DataCountry: dataCountry, Location: location,
	}
}
