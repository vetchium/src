import "../../common/localization.tsp";
import "../details.tsp";

namespace Vetchium.Problem;

const HubSignupDomainNotAllowedError = #{
  type: "vetchium-problem-details/hub-signup-domain-not-allowed",
  title: "Hub signup domain not allowed",
  status: 403,
  detail: "This tenant does not allow Hub signup with that email domain",
};
alias HubSignupDomainNotAllowedErrorResponse = Response<
  403,
  typeof HubSignupDomainNotAllowedError
>;

const InvalidHubSignupTokenError = #{
  type: "vetchium-problem-details/hub-invalid-signup-token",
  title: "Invalid Hub signup token",
  status: 401,
  detail: "Signup token is invalid, expired, consumed, or no longer eligible",
};
alias InvalidHubSignupTokenErrorResponse = AuthenticationResponse<
  "VetchiumSignup realm=\"hub\"",
  typeof InvalidHubSignupTokenError
>;

const HubSignupUnavailableError = #{
  type: "vetchium-problem-details/hub-signup-unavailable",
  title: "Hub signup unavailable",
  status: 403,
  detail: "This location is not accepting signup for your country. Choose another location or try again later.",
};
alias HubSignupUnavailableErrorResponse = Response<
  403,
  typeof HubSignupUnavailableError
>;

/** The account email is already registered at another tenant. Revealed only
 * at completion, once the caller has proven mailbox control: the request-time
 * response never distinguishes this from an unregistered address (GU-SIG-005).
 */
model HubAccountHomedElsewhereDetails {
  type: "vetchium-problem-details/hub-account-homed-elsewhere";
  title: "Hub account stored in another location";
  status: 409;
  detail: "This email address has a Hub account in another location";

  /** The data country of the account. */
  data_country: Vetchium.CountryCode;

  /** The location of the account's tenant in the country table. The portal
   * names it in the viewer's language and selects it for sign-in. */
  location: string;

  instance?: string;
}
alias HubAccountHomedElsewhereErrorResponse = Response<
  409,
  HubAccountHomedElsewhereDetails
>;
