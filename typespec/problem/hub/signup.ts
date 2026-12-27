import { isCountryCode } from "../../common/countries.ts";
import type { CountryCode } from "../../common/localization.ts";
import type { Details } from "../details.ts";

export const SignupDomainNotAllowedError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-signup-domain-not-allowed",
  title: "Hub signup domain not allowed",
  status: 403,
  detail: "This tenant does not allow Hub signup with that email domain",
};

export const InvalidSignupTokenError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-invalid-signup-token",
  title: "Invalid Hub signup token",
  status: 401,
  detail: "Signup token is invalid, expired, consumed, or no longer eligible",
};

export const SignupUnavailableError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-signup-unavailable",
  title: "Hub signup unavailable",
  status: 403,
  detail:
    "This location is not accepting signup for your country. Choose another location or try again later.",
};

export const HubAccountHomedElsewhereErrorType =
  "vetchium-problem-details/hub-account-homed-elsewhere";

export interface HubAccountHomedElsewhereDetails extends Details {
  type: typeof HubAccountHomedElsewhereErrorType;
  data_country: CountryCode;
  location: string;
}

export function isHubAccountHomedElsewhereProblem(
  value: unknown,
): value is HubAccountHomedElsewhereDetails {
  if (typeof value !== "object" || value === null) return false;
  const problem = value as Record<string, unknown>;
  return (
    problem.type === HubAccountHomedElsewhereErrorType &&
    isCountryCode(problem.data_country) &&
    typeof problem.location === "string"
  );
}
