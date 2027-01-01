import "@typespec/http";
import "@typespec/openapi";

import "../../common/authentication.tsp";
import "../../common/common.tsp";
import "../../common/localization.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/orgs/authentication.tsp";
import "../../problem/orgs/suspension.tsp";
import "../authorization/types.tsp";
import "../marketplace/capabilities.tsp";
import "../subscriptions/plans.tsp";
import "../types.tsp";

using TypeSpec.Http;

namespace Vetchium.Orgs;

/** A suspended Org lost its only domain and may only restore it. */
enum OrgState {
  Active: "active",
  Suspended: "suspended",
}

/** verified and failing Orgs own the domain; a released domain is no longer
 * owned and may be claimed again by any Org that proves it. */
enum DomainVerificationState {
  Verified: "verified",
  Failing: "failing",
  Released: "released",
}

model DomainStatus {
  domain: OrgDomain;
  state: DomainVerificationState;
  dns_record_name: string;
  dns_record_value: string;
  last_verified_at: utcDateTime;

  /** Set while failing. */
  failing_since: utcDateTime | null;

  /** When a failing domain will be released unless the record returns. */
  release_after: utcDateTime | null;
}

model OrgSummary {
  display_name: DisplayName;

  /** Where the Org is based; new Openings start with it as the employing
   * country. */
  country: Vetchium.CountryCode;

  /** The language of mail addressed to the Org rather than to one of its
   * users, such as invitations, and of a new Opening. */
  default_language: FrontendLocale;

  org_state: OrgState;
  domain: DomainStatus;
}

model MyInfoResponse {
  email_address: EmailAddress;
  preferred_language: FrontendLocale;

  /** Effective permissions, including permissions implied by other grants. */
  permissions: OrgPermissionID[];

  totp_enabled: boolean;
  recovery_codes_remaining: Vetchium.Authentication.TOTPRecoveryCodeCount;

  /** When this session last completed full authentication, so the portal can
   * ask for step-up before a credential change rather than after a refusal. */
  session_authenticated_at: utcDateTime;

  org: OrgSummary;
  plan_oid: OrgPlanOID;

  /**
   * A short-lived signed URL for the Org logo, present only while a logo is
   * set. The image is served from the region's media origin.
   */
  logo_url?: string;

  marketplace: MarketplaceRoles;

  /** Whether this user hid the setup card on Home. */
  home_setup_dismissed: boolean;
}

model DismissHomeSetupRequest {}

/**
 * What the Org does in the marketplace, which decides the navigation groups
 * the portal shows; the API still decides every action.
 */
model MarketplaceRoles {
  /**
   * The Capabilities the Org has a Listing or an engagement as provider for,
   * each once, in no particular order; empty when it provides nothing.
   */
  capabilities: Vetchium.Orgs.Marketplace.Capability[];
}

/** The outcome of this lookup. inconclusive means the DNS query failed and
 * nothing changed. */
enum DomainCheckResult {
  Present: "present",
  Absent: "absent",
  Inconclusive: "inconclusive",
}

model CheckDomainResponse {
  check_result: DomainCheckResult;
  org: OrgSummary;
}

@route("/api/orgs")
@tag("Org account")
interface AccountOperations {
  @route("/my-info")
  @get
  @useAuth(BearerAuth)
  myInfo():
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: MyInfoResponse;
      }
    | Vetchium.Problem.OrgAuthenticationRequiredErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;

  /** Hides the setup card on Home for this user, on every device. Dismissing
   * again changes nothing. */
  @route("/dismiss-home-setup")
  @post
  @useAuth(BearerAuth)
  dismissHomeSetup(@body request: DismissHomeSetupRequest):
    | {
        @statusCode status_code: 204;
        @header("Cache-Control") cache_control: "no-store";
      }
    | Vetchium.Problem.InvalidJSONErrorResponse
    | Vetchium.Problem.OrgAuthenticationRequiredErrorResponse
    | Vetchium.Problem.OrgSuspendedErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;

  /** Look up the domain's TXT record now instead of waiting for the next
   * scheduled check. A present record restores a failing domain, and re-claims
   * a released one for a suspended Org if no other Org has claimed it. */
  @route("/check-domain")
  @post
  @useAuth(BearerAuth)
  checkDomain():
    | {
        @statusCode status_code: 200;
        @header("Cache-Control") cache_control: "no-store";
        @body body: CheckDomainResponse;
      }
    | Vetchium.Problem.OrgAuthenticationRequiredErrorResponse
    | Vetchium.Problem.OrgPermissionRequiredErrorResponse
    | Vetchium.Problem.RateLimitExceededErrorResponse
    | Vetchium.Problem.InternalServerErrorResponse;
}
