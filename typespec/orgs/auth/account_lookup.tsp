import "@typespec/http";

import "../../directory/directory.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/orgs/authentication.tsp";
import "../types.tsp";

using TypeSpec.Http;

namespace Vetchium.Orgs;

model FindOrgRequest {
  domain: OrgDomain;
}

model FindOrgResponse {
  /** The tenant that the portal signs in to; one of its own table. */
  tenant_id: Vetchium.Directory.TenantID;
}

@route("/api/orgs")
@tag("Org lookup")
interface AccountLookupOperations {
  /**
   * Takes no session. A released domain still finds its last Org until another
   * Org that claims it becomes active.
   */
  @route("/find-org")
  @post
  findOrg(@body request: FindOrgRequest):
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: FindOrgResponse;
      }
    | Vetchium.Problem.InvalidJSONErrorResponse
    | Vetchium.Problem.ValidationFailedErrorResponse
    | Vetchium.Problem.OrgDomainUnknownErrorResponse
    | Vetchium.Problem.IngressRateLimitedResponse
    | Vetchium.Problem.InternalServerErrorResponse
    | Vetchium.Problem.AccountLookupUnavailableErrorResponse;
}
