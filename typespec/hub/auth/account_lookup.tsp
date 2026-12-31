import "@typespec/http";

import "../../common/common.tsp";
import "../../directory/directory.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub;

model FindHubAccountRequest {
  email_address: EmailAddress;
}

model FindHubAccountResponse {
  /** The tenant that the portal signs in to; one of its own table. */
  tenant_id: Vetchium.Directory.TenantID;
}

@route("/api/hub")
@tag("Hub account lookup")
interface AccountLookupOperations {
  /**
   * Takes no session. An address with no account gets a made-up tenant, the
   * same from every tenant, so the answer does not say whether it is
   * registered.
   */
  @route("/find-hub-account")
  @post
  findHubAccount(@body request: FindHubAccountRequest):
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: FindHubAccountResponse;
      }
    | Vetchium.Problem.InvalidJSONErrorResponse
    | Vetchium.Problem.ValidationFailedErrorResponse
    | Vetchium.Problem.IngressRateLimitedResponse
    | Vetchium.Problem.InternalServerErrorResponse
    | Vetchium.Problem.AccountLookupUnavailableErrorResponse;
}
