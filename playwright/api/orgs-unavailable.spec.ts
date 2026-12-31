import {
  type CompleteSignupRequest,
  currentTermsVersion,
  type RequestSignupRequest,
} from "typespec/orgs/auth/signup";
import { expectProblem } from "../lib/admin-api.ts";
import { test } from "../lib/admin-fixtures.ts";
import { uniqueOrgDomain } from "../lib/dev-dns.ts";
import { cleanupOrg, OrgsAPI, orgPassword } from "../lib/orgs-api.ts";

// A second sgp API process has fixed unavailable-service settings. It shares
// only test-owned records with the regular API; no running config is changed.
const unavailableOrigin = "http://127.0.0.1:18084";
const signupUnavailable = "vetchium-problem-details/org-signup-unavailable";

test("disabled Org signup refuses both requesting and completing signup", async ({
  request,
}) => {
  const api = new OrgsAPI(request, "sgp", unavailableOrigin);
  const domain = uniqueOrgDomain();
  const body: RequestSignupRequest = {
    email_address: `it@${domain}`,
    preferred_language: "en-US",
    data_country: "SG",
  };
  const completion: CompleteSignupRequest = {
    signup_token: "a".repeat(64),
    org_display_name: "Unavailable",
    accepted_terms_version: currentTermsVersion,
    password: orgPassword(),
  };
  try {
    await expectProblem(await api.requestSignup(body), 403, signupUnavailable);
    await expectProblem(
      await api.completeSignup(completion),
      403,
      signupUnavailable,
    );
  } finally {
    cleanupOrg(domain);
  }
});
