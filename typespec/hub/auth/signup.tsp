import "@typespec/http";
import "@typespec/openapi";

import "../../common/authentication.tsp";
import "../../common/common.tsp";
import "../../common/idempotency.tsp";
import "../../common/localization.tsp";
import "../../common/security-effects.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/hub/authentication.tsp";
import "../../problem/hub/signup.tsp";
import "../types.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub;

scalar HubSignupToken extends Vetchium.Authentication.OpaqueToken;

model RequestSignupRequest {
  email_address: EmailAddress;
  display_name: DisplayName;
  preferred_language: FrontendLocale;

  /** Where the account's data is stored. The profile's resident country
   * starts with it, and a later edit moves no data. */
  data_country: CountryCode;
}

model GetSignupDetailsRequest {
  signup_token: HubSignupToken;
}

model SignupDetailsResponse {
  /** The address the link was sent to, which completion gives the account. */
  email_address: EmailAddress;
}

model CompleteSignupRequest {
  signup_token: HubSignupToken;
  password: Vetchium.Authentication.NewPassword;
}

model CompleteSignupResponse {
  handle: HubHandle;
}

model SignupCompletionPendingResponse {
  @format("uuid")
  operation_id: string;
}

@route("/api/hub")
@tag("Hub signup")
interface SignupOperations {
  /** Queue a localized verification link under this tenant’s country and email admission policy. The account email is globally unique; an address already registered at another tenant gets the identical 202 here, with a notice naming that region instead of a signup link. */
  @route("/request-signup")
  @post
  @TypeSpec.OpenAPI.extension("x-vetchium-idempotency-replay-seconds", 86400)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-security-effects",
    #[
      Vetchium.SecurityEffect.CreateHubSignup,
      Vetchium.SecurityEffect.QueueHubSignupEmail
    ]
  )
  requestSignup(
    @header("Idempotency-Key") idempotency_key: IdempotencyKey,
    @body request: RequestSignupRequest,
  ):
    | {
        @statusCode status_code: 202;
        @header("Cache-Control") cache_control: "no-store";
      }
    | Vetchium.Problem.InvalidJSONErrorResponse
    | Vetchium.Problem.ValidationFailedErrorResponse
    | Vetchium.Problem.HubSignupDomainNotAllowedErrorResponse
    | Vetchium.Problem.IdempotencyKeyConflictErrorResponse
    | Vetchium.Problem.HubSignupUnavailableErrorResponse
    | Vetchium.Problem.SignupCountryNotAvailableErrorResponse
    | Vetchium.Problem.RateLimitExceededErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;

  /** Read the address an emailed token was sent to, without consuming it. The
   * token answers until it expires or is replaced, or, once a completion owns
   * it, until that completion resolves. */
  @route("/get-signup-details")
  @post
  getSignupDetails(@body request: GetSignupDetailsRequest):
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: SignupDetailsResponse;
      }
    | Vetchium.Problem.InvalidJSONErrorResponse
    | Vetchium.Problem.ValidationFailedErrorResponse
    | Vetchium.Problem.InvalidHubSignupTokenErrorResponse
    | Vetchium.Problem.RateLimitExceededErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;

  /** Consume the emailed token and create a Hub profile and password. */
  @route("/complete-signup")
  @post
  @TypeSpec.OpenAPI.extension("x-vetchium-idempotency-replay-seconds", 604800)
  @TypeSpec.OpenAPI.extension(
    "x-vetchium-security-effects",
    #[
      Vetchium.SecurityEffect.ConsumeHubSignup,
      Vetchium.SecurityEffect.CreateHubUser
    ]
  )
  completeSignup(
    @header("Idempotency-Key") idempotency_key: IdempotencyKey,
    @body request: CompleteSignupRequest,
  ):
    | {
        @statusCode status_code: 201;
        @header("Cache-Control") cache_control: "no-store";
        @body body: CompleteSignupResponse;
      }
    | {
        @statusCode status_code: 202;
        @header("Cache-Control") cache_control: "no-store";
        @body body: SignupCompletionPendingResponse;
      }
    | Vetchium.Problem.InvalidJSONErrorResponse
    | Vetchium.Problem.ValidationFailedErrorResponse
    | Vetchium.Problem.InvalidHubSignupTokenErrorResponse
    | Vetchium.Problem.HubAccountHomedElsewhereErrorResponse
    | Vetchium.Problem.IdempotencyKeyConflictErrorResponse
    | Vetchium.Problem.HubSignupUnavailableErrorResponse
    | Vetchium.Problem.RateLimitExceededErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;
}
