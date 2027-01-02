import type { ListOrgOpeningsResponse } from "typespec/hub/openings/public";
import type { SearchOpeningsResponse } from "typespec/hub/openings/search";
import { OpeningNotAcceptingError } from "typespec/problem/hub/applications";
import { OrgNotFoundError } from "typespec/problem/hub/openings";
import {
  AdminSuspendedError,
  AuthenticationRequiredError,
  InvalidCredentialsError,
} from "typespec/problem/orgs/authentication";
import { expect, test } from "../lib/admin-fixtures.ts";
import { deleteOrgVerificationRecord } from "../lib/dev-dns.ts";
import {
  cleanupApplicants,
  type HiringOrg,
  seedApplication,
} from "../lib/hiring-seed.ts";
import { hubIdempotencyKey } from "../lib/hub-api.ts";
import {
  cleanupApplicant,
  myApplication,
  seedApplicant,
} from "../lib/hub-applicant.ts";
import { expectProblem } from "../lib/hub-posts.ts";
import {
  AdminModerationAPI,
  cleanupModerationCases,
  expectDecided,
} from "../lib/moderation.ts";
import {
  addOrgMember,
  cleanupOrg,
  inviteeAddress,
  loginOrg,
  OrgsAPI,
  orgDID,
  orgEmailCount,
  orgEmailText,
  orgsIdempotencyKey,
  type SignedUpOrg,
  signupOrg,
} from "../lib/orgs-api.ts";
import { cleanupOutbox, publishedOpening } from "../lib/orgs-applications.ts";

const SUSPENSION = {
  reason_code: "V102",
  author_text: "Your Org broke a rule.",
} as const;

const NOTICE = "A moderation decision";

test("suspends and reinstates an Org", async ({ request }) => {
  test.setTimeout(240_000);
  const admin = new AdminModerationAPI(request);
  const api = new OrgsAPI(request, "sgp");
  let org: SignedUpOrg | undefined;
  let hiring: HiringOrg | undefined;
  let orgID = "";
  const newcomer = seedApplicant(request, "usa1", "Late Applicant");
  try {
    org = await signupOrg(api);
    orgID = orgDID(org.domain, "sgp");
    const owner = await loginOrg(api, org);
    // A user without org:superadmin gets no notice (MOD-NTC-002).
    const member = await addOrgMember(
      api,
      owner,
      org.domain,
      inviteeAddress(org.domain),
    );
    const { opening } = await publishedOpening(api, owner, org);
    hiring = {
      request,
      tenant: "sgp",
      api,
      owner,
      domain: org.domain,
      did: orgID,
      applicants: [],
    };
    const submitted = await seedApplication(hiring, opening.opening_number, {
      applicantTenant: "usa1",
    });
    const applicant = submitted.applicant;
    const reference = {
      domain: org.domain,
      opening_number: opening.opening_number,
      application_number: submitted.number,
    };
    const status = (await myApplication(applicant, reference)).status;

    const listed = async () => {
      const response = await applicant.hub.listOrgOpenings(
        { domain: org?.domain ?? "" },
        applicant.token,
      );
      expect(response.status(), await response.text()).toBe(200);
      return ((await response.json()) as ListOrgOpeningsResponse).openings.map(
        (item) => item.opening_number,
      );
    };
    const searched = async () => {
      // A keyword search is never cached, so it asks the Org's region now.
      const response = await applicant.hub.searchOpenings(
        { org_domain: org?.domain ?? "", keyword: "Engineer" },
        applicant.token,
      );
      expect(response.status(), await response.text()).toBe(200);
      return ((await response.json()) as SearchOpeningsResponse).openings;
    };
    expect(await listed()).toEqual([opening.opening_number]);

    const ownerAddress = org.emailAddress;
    const ownerMails = await orgEmailCount(ownerAddress);
    const memberMails = await orgEmailCount(member.emailAddress);

    const suspender = admin.moderator(["admin:suspend_accounts"]);
    const found = await admin.openCase(org.domain, suspender);
    await expectDecided(
      await admin.suspend(
        {
          case_id: found.case_id,
          version: found.version,
          ...SUSPENSION,
          notify: true,
        },
        suspender.token,
      ),
    );
    const notice = await orgEmailText(request, ownerAddress, NOTICE);
    expect(notice).toContain(`Org: ${org.domain}`);
    expect(notice).toContain("Concerns: Your Org");
    expect(notice).toContain("Decision: Suspended");
    expect(notice).toContain("Reason: V102 Scam or fraud");
    expect(notice).toContain(SUSPENSION.author_text);

    // MOD-ORG-001, MOD-ORG-002.
    for (const token of [owner, member.token]) {
      await expectProblem(
        await api.myInfo(token),
        401,
        AuthenticationRequiredError.type,
      );
    }
    const login = (password: string) =>
      api.post("/login", {
        domain: org?.domain,
        email_address: ownerAddress,
        password,
      });
    const refused = await login(org.password);
    expect(refused.status()).toBe(403);
    expect(await refused.json()).toMatchObject({
      type: AdminSuspendedError.type,
      ...SUSPENSION,
    });
    const wrong = await login(`${org.password}-wrong`);
    expect(wrong.status()).toBe(401);
    const wrongBody = await wrong.json();
    expect(wrongBody.type).toBe(InvalidCredentialsError.type);
    expect(wrongBody).not.toHaveProperty("reason_code");
    const reset = await api.post(
      "/request-password-reset",
      { domain: org.domain, email_address: ownerAddress },
      { idempotencyKey: orgsIdempotencyKey() },
    );
    expect(reset.status(), await reset.text()).toBe(202);

    // MOD-ORG-003: the Hub hides the Org and takes no application, and the
    // applicant still sees the application and can withdraw it.
    await expectProblem(
      await applicant.hub.listOrgOpenings(
        { domain: org.domain },
        applicant.token,
      ),
      404,
      OrgNotFoundError.type,
    );
    await expectProblem(
      await applicant.hub.getOrgOpening(
        { domain: org.domain, opening_number: opening.opening_number },
        applicant.token,
      ),
      404,
      OrgNotFoundError.type,
    );
    expect(await searched()).toEqual([]);
    await expectProblem(
      await newcomer.hub.applyToOpening(
        { domain: org.domain, opening_number: opening.opening_number },
        { token: newcomer.token, idempotencyKey: hubIdempotencyKey() },
      ),
      OpeningNotAcceptingError.status,
      OpeningNotAcceptingError.type,
    );
    expect((await myApplication(applicant, reference)).status).toBe(status);
    const withdrawn = await applicant.hub.withdrawApplication(reference, {
      token: applicant.token,
      idempotencyKey: hubIdempotencyKey(),
    });
    expect(withdrawn.status(), await withdrawn.text()).toBe(200);
    expect((await myApplication(applicant, reference)).status).toBe(
      "withdrawn",
    );

    await expectDecided(
      await admin.reinstate(
        {
          case_id: found.case_id,
          version: await admin.version(found.case_id, suspender),
          notify: true,
        },
        suspender.token,
      ),
    );
    await expect
      .poll(() => orgEmailText(request, ownerAddress, NOTICE), {
        timeout: 30_000,
      })
      .toContain("Decision: Reinstated");
    // The two notices and nothing else: no reset email while suspended, and no
    // notice to the member.
    expect(await orgEmailCount(ownerAddress)).toBe(ownerMails + 2);
    expect(await orgEmailCount(member.emailAddress)).toBe(memberMails);

    // MOD-ORG-004: the domain is verified, so the Org is active again.
    await expectProblem(
      await api.myInfo(owner),
      401,
      AuthenticationRequiredError.type,
    );
    await loginOrg(api, org);
    await expect.poll(listed).toEqual([opening.opening_number]);
  } finally {
    admin.cleanup();
    cleanupModerationCases("sgp", [orgID]);
    cleanupApplicant(newcomer, [{ tenant: "sgp", did: orgID }]);
    if (hiring !== undefined) cleanupApplicants(hiring);
    if (org !== undefined) {
      cleanupOutbox(org.domain, "sgp");
      cleanupOrg(org.domain, "sgp");
      await deleteOrgVerificationRecord(org.domain);
    }
  }
});
