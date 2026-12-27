import { createHash, randomUUID } from "node:crypto";
import type { APIRequestContext } from "@playwright/test";
import { expect, test } from "@playwright/test";
import type { LoginResponse } from "typespec/hub/auth/login";
import type { CompleteSignupResponse } from "typespec/hub/auth/signup";
import { hubUserDIDForHandle, type TestTenant } from "./admin-db.ts";
import { hubIdempotencyKey, MAILPIT_ORIGIN } from "./hub-api.ts";
import {
  apiOrigin,
  emailedLinkToken,
  HUB_PORTAL,
  linkPlace,
} from "./portals.ts";

export interface SignedUpHubUser {
  hubUserDID: string;
  handle: string;
  password: string;
  dataCountry: string;
}

// Two data countries that each CI tenant holds.
const TENANT_COUNTRIES = {
  deu: ["DE", "AT"],
  ind1: ["IN", "NP"],
  sgp: ["SG", "MY"],
  usa1: ["US", "MX"],
} as const satisfies Record<TestTenant, readonly [string, string]>;

/** The first country of each tenant, for a spec that needs one country. */
export const DEFAULT_COUNTRY: Record<TestTenant, string> = {
  deu: TENANT_COUNTRIES.deu[0],
  ind1: TENANT_COUNTRIES.ind1[0],
  sgp: TENANT_COUNTRIES.sgp[0],
  usa1: TENANT_COUNTRIES.usa1[0],
};

const newAccounts = new Map<string, number>();

/**
 * The data country of a tenant's next new account in the running test: its
 * two countries in turn. The test's title picks the first one, so each run of
 * a test uses the same countries whatever ran before it. The signup helpers
 * name the country in a test step, so a failure report shows it.
 */
export function nextCountry(tenant: TestTenant): string {
  const { testId, retry, repeatEachIndex, titlePath } = test.info();
  const key = [testId, retry, repeatEachIndex, tenant].join(" ");
  const count =
    newAccounts.get(key) ??
    createHash("sha256").update(titlePath.join(" ")).digest().readUInt8(0);
  newAccounts.set(key, count + 1);
  return TENANT_COUNTRIES[tenant][count % 2 === 0 ? 0 : 1];
}

/**
 * The text of every message to `email`, newest first. An address can receive
 * other mail around a signup, such as an email-change notice, so callers look
 * for the message they expect rather than trusting the latest one. Mailpit is
 * called with plain fetch so API-coverage tracking ignores it.
 */
export async function mailTexts(email: string): Promise<string[]> {
  const search = await fetch(
    `${MAILPIT_ORIGIN}/api/v1/search?query=${encodeURIComponent(`to:${email}`)}`,
  );
  if (!search.ok) return [];
  const { messages } = (await search.json()) as { messages: { ID: string }[] };
  return Promise.all(
    messages.map(async ({ ID }) => {
      const message = await fetch(`${MAILPIT_ORIGIN}/view/${ID}.txt`);
      return message.ok ? message.text() : "";
    }),
  );
}

interface SignupOptions {
  displayName?: string;
  language?: string;
  residentCountry?: string;
}

/**
 * Signs up a new Hub user in a tenant, following the email verification link
 * through Mailpit, and returns the identifiers and password the caller needs
 * to log in and clean up. Every idempotency key used is appended to `keys` for
 * cleanup.
 */
export async function signup(
  request: APIRequestContext,
  tenant: TestTenant,
  email: string,
  keys: string[],
  options: SignupOptions = {},
): Promise<SignedUpHubUser> {
  const country = options.residentCountry ?? nextCountry(tenant);
  return test.step(`Hub signup at ${tenant} from ${country}`, () =>
    signupFrom(request, tenant, email, keys, country, options));
}

async function signupFrom(
  request: APIRequestContext,
  tenant: TestTenant,
  email: string,
  keys: string[],
  residentCountry: string,
  options: SignupOptions,
): Promise<SignedUpHubUser> {
  const displayName = options.displayName ?? "Independent User";
  const language = options.language ?? "en-US";
  const signupKey = hubIdempotencyKey();
  const completeKey = hubIdempotencyKey();
  keys.push(signupKey, completeKey);
  const origin = apiOrigin(tenant);
  const response = await request.post(`${origin}/api/hub/request-signup`, {
    headers: { "Idempotency-Key": signupKey },
    data: {
      email_address: email,
      display_name: displayName,
      preferred_language: language,
      data_country: residentCountry,
    },
  });
  expect(response.status(), await response.text()).toBe(202);
  const link = `${HUB_PORTAL}/complete-signup?${linkPlace(tenant, residentCountry)}&token=`;
  let text = "";
  await expect
    .poll(
      async () => {
        text =
          (await mailTexts(email)).find((body) => body.includes(link)) ?? "";
        return text;
      },
      { timeout: 15000 },
    )
    .toContain(link);
  const token = emailedLinkToken(text, "/complete-signup", tenant);
  expect(token).toBeDefined();
  const password = `Password!${randomUUID()}`;
  const complete = await request.post(`${origin}/api/hub/complete-signup`, {
    headers: { "Idempotency-Key": completeKey },
    data: { signup_token: token, password },
  });
  expect(complete.status(), await complete.text()).toBe(201);
  const body = (await complete.json()) as CompleteSignupResponse;
  return {
    hubUserDID: hubUserDIDForHandle(body.handle, tenant),
    handle: body.handle,
    password,
    dataCountry: residentCountry,
  };
}

/** Logs in a signed-up Hub user and returns a bearer session token. */
export async function login(
  request: APIRequestContext,
  tenant: TestTenant,
  email: string,
  password: string,
): Promise<string> {
  const response = await request.post(`${apiOrigin(tenant)}/api/hub/login`, {
    data: { email_address: email, password },
  });
  expect(response.status(), await response.text()).toBe(200);
  const body = (await response.json()) as LoginResponse;
  if (body.authentication_state !== "authenticated") {
    throw new Error("login unexpectedly required a second factor");
  }
  return body.session_token;
}
