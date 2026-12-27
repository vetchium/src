import { randomUUID } from "node:crypto";
import type { APIRequestContext } from "@playwright/test";
import type {
  CompleteSignupRequest,
  CompleteSignupResponse,
  RequestSignupRequest,
  SignupCompletionPendingResponse,
} from "typespec/hub/auth/signup";
import type { HubAccountHomedElsewhereDetails } from "typespec/problem/hub/signup";
import { expectProblem, responseJSON } from "../lib/admin-api.ts";
import {
  auditEventJSONForTenant,
  cleanupHubIdempotency,
  cleanupHubSignupDomain,
  cleanupHubUser,
  countryShardID,
  hubSignupCompletionState,
  seedHubSignupDomain,
  sqlLiteral,
  type TestTenant,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI, hubIdempotencyKey, MAILPIT_ORIGIN } from "../lib/hub-api.ts";
import { DEFAULT_COUNTRY, signup } from "../lib/hub-signup.ts";
import { orgEmailCount } from "../lib/orgs-api.ts";
import { emailedLinkToken, HUB_PORTAL, linkPlace } from "../lib/portals.ts";

/** Each test owns an allowlisted domain and removes everything it created. */
function testDomain(): string {
  return `e2e-${randomUUID()}.example.test`;
}

function addressAt(domain: string): string {
  return `e2e+${randomUUID()}@${domain}`;
}

async function latestMail(
  request: APIRequestContext,
  address: string,
  expected: string,
): Promise<string> {
  const mailbox = `${MAILPIT_ORIGIN}/view/latest.txt?query=${encodeURIComponent(
    `to:${address}`,
  )}`;
  let text = "";
  await expect
    .poll(
      async () => {
        const mail = await request.get(mailbox);
        text = mail.ok() ? await mail.text() : "";
        return text;
      },
      { timeout: 15_000 },
    )
    .toContain(expected);
  return text;
}

function requestSignupBody(
  email: string,
  tenant: TestTenant,
): RequestSignupRequest {
  return {
    email_address: email,
    display_name: "Race Signer",
    preferred_language: "en-US",
    data_country: DEFAULT_COUNTRY[tenant],
  };
}

/** Requests signup and returns the raw 64-hex complete-signup token from the
 * mail Mailpit received, without asserting on the outcome the way
 * `lib/hub-signup.ts`'s `signup()` does — the tests here need to inspect or
 * interleave the two steps themselves. */
async function requestSignupAndGetToken(
  request: APIRequestContext,
  hub: HubAPI,
  tenant: TestTenant,
  email: string,
  key: string,
): Promise<string> {
  const requested = await hub.post(
    "/request-signup",
    requestSignupBody(email, tenant),
    {
      idempotencyKey: key,
    },
  );
  expect(requested.status(), await requested.text()).toBe(202);
  const mail = await latestMail(
    request,
    email,
    `${HUB_PORTAL}/complete-signup?${linkPlace(tenant)}&token=`,
  );
  const token = emailedLinkToken(mail, "/complete-signup", tenant);
  expect(token).toBeDefined();
  return token as string;
}

test("a signup request for an address already registered elsewhere sends no link and is audited", async ({
  request,
}) => {
  const domain = testDomain();
  const keys: string[] = [];
  const usa1Keys: string[] = [];
  const email = addressAt(domain);
  try {
    seedHubSignupDomain(domain, "sgp");
    seedHubSignupDomain(domain, "usa1");
    const [signupKey, completeKey] = [hubIdempotencyKey(), hubIdempotencyKey()];
    keys.push(signupKey, completeKey);
    await signup(request, "sgp", email, keys, {
      displayName: "Sgp Owner",
      residentCountry: DEFAULT_COUNTRY.sgp,
    });

    const usa1 = new HubAPI(request, "usa1");
    const requestKey = hubIdempotencyKey();
    usa1Keys.push(requestKey);
    const requested = await usa1.post(
      "/request-signup",
      requestSignupBody(email, "usa1"),
      { idempotencyKey: requestKey },
    );
    expect(requested.status(), await requested.text()).toBe(202);

    const mail = await latestMail(request, email, "already have an account");
    expect(mail).toContain("for Singapore, stored in Singapore");
    expect(mail).toContain(`${HUB_PORTAL}/login?${linkPlace("sgp")}`);
    expect(mail).not.toContain("complete-signup");

    const audit = auditEventJSONForTenant(
      "usa1",
      `idempotency_key = ${sqlLiteral(requestKey)}`,
    );
    expect(audit).toHaveLength(1);
    expect(audit[0]).toMatchObject({
      action: "hub.signup.rejected",
      payload: {
        reason: "email_registered_elsewhere",
        country_shard_id: countryShardID("sgp"),
      },
    });
    expect(audit[0]?.payload).not.toHaveProperty("home_tenant_id");
  } finally {
    cleanupHubUser(email, "sgp");
    cleanupHubUser(email, "usa1");
    cleanupHubIdempotency(keys, "sgp");
    cleanupHubIdempotency(usa1Keys, "usa1");
    cleanupHubSignupDomain(domain, "sgp");
    cleanupHubSignupDomain(domain, "usa1");
  }
});

test("an existing account's email names its country and location in every locale, here and elsewhere", async ({
  request,
}) => {
  const domain = testDomain();
  const email = addressAt(domain);
  const keys: string[] = [];
  const remoteKeys: string[] = [];
  const notices = [
    ["en-US", "for Singapore, stored in Singapore"],
    ["de-DE", "gespeichert am Standort Singapur"],
    ["ta", "சிங்கப்பூர் நாட்டிற்கான"],
  ] as const;
  try {
    seedHubSignupDomain(domain, "sgp");
    seedHubSignupDomain(domain, "usa1");
    await signup(request, "sgp", email, keys, {
      displayName: "Sgp Owner",
      residentCountry: DEFAULT_COUNTRY.sgp,
    });
    let mails = await orgEmailCount(email);
    for (const [tenant, tenantKeys] of [
      ["sgp", keys],
      ["usa1", remoteKeys],
    ] as const) {
      for (const [locale, notice] of notices) {
        const key = hubIdempotencyKey();
        tenantKeys.push(key);
        const response = await new HubAPI(request, tenant).post(
          "/request-signup",
          { ...requestSignupBody(email, tenant), preferred_language: locale },
          { idempotencyKey: key },
        );
        // The answer is the one a free address gets.
        expect(response.status(), await response.text()).toBe(202);
        mails += 1;
        await expect
          .poll(() => orgEmailCount(email), { timeout: 15_000 })
          .toBe(mails);
        const mail = await latestMail(request, email, notice);
        expect(mail).toContain(`${HUB_PORTAL}/login?${linkPlace("sgp")}`);
        expect(mail).not.toContain("complete-signup");
        expect(mail).not.toContain("sgp ");
        const audit = auditEventJSONForTenant(
          tenant,
          `idempotency_key = ${sqlLiteral(key)}`,
        );
        expect(audit).toHaveLength(1);
        expect(audit[0]).toMatchObject({
          action: "hub.signup.rejected",
          payload: {
            reason:
              tenant === "sgp"
                ? "email_already_registered"
                : "email_registered_elsewhere",
            country_shard_id: countryShardID("sgp"),
          },
        });
      }
    }
  } finally {
    cleanupHubUser(email, "sgp");
    cleanupHubUser(email, "usa1");
    cleanupHubIdempotency(keys, "sgp");
    cleanupHubIdempotency(remoteKeys, "usa1");
    cleanupHubSignupDomain(domain, "sgp");
    cleanupHubSignupDomain(domain, "usa1");
  }
});

test("racing signups for the same address: the second completion is sent to the first's region", async ({
  request,
}) => {
  const domain = testDomain();
  const email = addressAt(domain);
  const sgpKeys: string[] = [];
  const usa1Keys: string[] = [];
  try {
    seedHubSignupDomain(domain, "sgp");
    seedHubSignupDomain(domain, "usa1");
    const sgp = new HubAPI(request, "sgp");
    const usa1 = new HubAPI(request, "usa1");

    // Both requests are issued before either completes: at this point the
    // address is not yet claimed anywhere, so both get a real signup link.
    const sgpSignupKey = hubIdempotencyKey();
    sgpKeys.push(sgpSignupKey);
    const sgpToken = await requestSignupAndGetToken(
      request,
      sgp,
      "sgp",
      email,
      sgpSignupKey,
    );
    const usa1SignupKey = hubIdempotencyKey();
    usa1Keys.push(usa1SignupKey);
    const usa1Token = await requestSignupAndGetToken(
      request,
      usa1,
      "usa1",
      email,
      usa1SignupKey,
    );

    const sgpCompleteKey = hubIdempotencyKey();
    sgpKeys.push(sgpCompleteKey);
    const sgpCompleted = await sgp.post(
      "/complete-signup",
      {
        signup_token: sgpToken,
        password: `Password!${randomUUID()}`,
      } satisfies CompleteSignupRequest,
      { idempotencyKey: sgpCompleteKey },
    );
    expect(sgpCompleted.status(), await sgpCompleted.text()).toBe(201);
    await responseJSON<CompleteSignupResponse>(sgpCompleted);

    const usa1CompleteKey = hubIdempotencyKey();
    usa1Keys.push(usa1CompleteKey);
    const usa1CompleteBody: CompleteSignupRequest = {
      signup_token: usa1Token,
      password: `Password!${randomUUID()}`,
    };
    const lost = await usa1.post("/complete-signup", usa1CompleteBody, {
      idempotencyKey: usa1CompleteKey,
    });
    await expectProblem(
      lost,
      409,
      "vetchium-problem-details/hub-account-homed-elsewhere",
    );
    const lostBody = await responseJSON<HubAccountHomedElsewhereDetails>(lost);
    expect(lostBody.data_country).toBe("SG");
    expect(lostBody.location).toBe("singapore");
    expect(lostBody).not.toHaveProperty("tenant_id");
    expect(lostBody).not.toHaveProperty("hub_url");

    const state = hubSignupCompletionState(email, "usa1");
    expect(state).toMatchObject({
      state: "failed",
      attemptCount: 0,
      failureReason: "email_registered_elsewhere",
      conflictingHomeTenantID: "sgp",
      localAccountCreated: false,
    });

    // A replay with the same token and idempotency key reaches the same,
    // already-terminal outcome rather than re-deriving it.
    const replay = await usa1.post("/complete-signup", usa1CompleteBody, {
      idempotencyKey: usa1CompleteKey,
    });
    await expectProblem(
      replay,
      409,
      "vetchium-problem-details/hub-account-homed-elsewhere",
    );
  } finally {
    cleanupHubUser(email, "sgp");
    cleanupHubUser(email, "usa1");
    cleanupHubIdempotency(sgpKeys, "sgp");
    cleanupHubIdempotency(usa1Keys, "usa1");
    cleanupHubSignupDomain(domain, "sgp");
    cleanupHubSignupDomain(domain, "usa1");
  }
});

test("ind1 signup completion is pending while the coordinator is unreachable and never activates a user", async ({
  request,
}) => {
  const domain = testDomain();
  const email = addressAt(domain);
  const keys: string[] = [];
  try {
    seedHubSignupDomain(domain, "ind1");
    const ind1 = new HubAPI(request, "ind1");
    const signupKey = hubIdempotencyKey();
    keys.push(signupKey);
    // config/ci/ind1.json deliberately points ind1's mesh-api at an
    // unreachable coordinator; request-signup still fails open and sends a
    // real link (GU-SIG-002), since resolving the address is a best-effort
    // convenience, not the authoritative gate.
    const token = await requestSignupAndGetToken(
      request,
      ind1,
      "ind1",
      email,
      signupKey,
    );

    const completeKey = hubIdempotencyKey();
    keys.push(completeKey);
    const completed = await ind1.post(
      "/complete-signup",
      {
        signup_token: token,
        password: `Password!${randomUUID()}`,
      } satisfies CompleteSignupRequest,
      { idempotencyKey: completeKey },
    );
    expect(completed.status(), await completed.text()).toBe(202);
    const pending =
      await responseJSON<SignupCompletionPendingResponse>(completed);
    expect(pending.operation_id).toBeTruthy();

    const state = hubSignupCompletionState(email, "ind1");
    expect(state).toMatchObject({ localAccountCreated: false });
    expect(state?.state).not.toBe("completed");
  } finally {
    cleanupHubUser(email, "ind1");
    cleanupHubIdempotency(keys, "ind1");
    cleanupHubSignupDomain(domain, "ind1");
  }
});
