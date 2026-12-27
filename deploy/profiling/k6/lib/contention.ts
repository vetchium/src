import { check, fail, sleep } from "k6";
import crypto from "k6/crypto";
import exec from "k6/execution";
import type { ApplyToOpeningRequest } from "typespec/hub/applications/applications";
import type { FindHubAccountRequest } from "typespec/hub/auth/account_lookup";
import type { LoginRequest, VerifyTFARequest } from "typespec/hub/auth/login";
import type {
  ConfirmTOTPEnrollmentRequest,
  StartTOTPEnrollmentResponse,
} from "typespec/hub/auth/totp";
import type { FollowUserRequest } from "typespec/hub/follows/follows";
import type { HubSendChatRequestRequest } from "typespec/hub/messages/messages";
import type { SearchOpeningsRequest } from "typespec/hub/openings/search";
import type { CreatePostRequest } from "typespec/hub/posts/posts";
import type { FindOrgRequest } from "typespec/orgs/auth/account_lookup";
import type {
  CreatePipelineTemplateRequest,
  PipelineTemplate,
} from "typespec/orgs/hiring/pipelines";
import type {
  Engagement,
  ProposeEngagementRequest,
} from "typespec/orgs/marketplace/engagements";
import type {
  CreateListingRequest,
  Listing,
} from "typespec/orgs/marketplace/listings";
import type {
  CreateOpeningRequest,
  RequestOpeningChangeRequest,
} from "typespec/orgs/openings/openings";
import type { OrgOpening } from "typespec/orgs/openings/types";
import type { AcceptInvitationRequest } from "typespec/orgs/users/invitations";
import {
  type HubUser,
  hubEmail,
  hubUsers,
  type OrgAccount,
  orgs,
  password,
  regions,
} from "./accounts.ts";
import { hub, orgs as orgsApi } from "./client.ts";
import { openingContent } from "./content.ts";
import { stringEnv } from "./env.ts";

// The load of the lock-contention scenarios of docs/query-locking.md section
// 5, of the sign-in lookup, and of an Opening search over the tenants. It
// builds its own Listing, engagement, and second factors, and consumes the
// seeded invitations, so it runs once on a deploy, after the content phases.

// Followers of the one busy author, and Hub users with a second factor. The
// latter are the last of the region: enabling the factor ends their seeded
// sessions, so no other request uses them.
const totpUsers = 20;
const followers = 100;

interface Data {
  region: string;
  opening: number;
  consumer: string;
  agency: string;
  // Second-factor secrets, in the order of the last users of the region.
  secrets: string[];
}

function first<T>(value: T | undefined, what: string): T {
  if (value === undefined) fail(`the seed has no ${what}`);
  return value as T;
}

function decodeBase32(value: string): ArrayBuffer {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  const bytes: number[] = [];
  let buffer = 0;
  let bits = 0;
  for (const character of value.replace(/[\s=]/g, "").toUpperCase()) {
    buffer = ((buffer << 5) | alphabet.indexOf(character)) & 0xffff;
    bits += 5;
    if (bits >= 8) {
      bits -= 8;
      bytes.push((buffer >> bits) & 0xff);
    }
  }
  return new Uint8Array(bytes).buffer;
}

// RFC 6238 with SHA-1, six digits, and 30 s steps.
function totpCode(secret: string): string {
  const counter = new ArrayBuffer(8);
  new DataView(counter).setUint32(4, Math.floor(Date.now() / 30_000));
  const digest = crypto.hmac("sha1", decodeBase32(secret), counter, "hex");
  const offset = Number.parseInt(digest.slice(-1), 16);
  const value =
    (Number.parseInt(digest.slice(offset * 2, offset * 2 + 8), 16) &
      0x7fffffff) %
    1_000_000;
  return String(value).padStart(6, "0");
}

// Signs a seeded Hub user in with the password, and with the second factor
// when a secret is given. Answers the session token.
function signIn(region: string, index: number, secret?: string): string {
  const anonymous = hub(region, "");
  const request: LoginRequest = {
    email_address: hubEmail(region, index),
    password: password(),
  };
  const answer = anonymous.post<{
    session_token?: string;
    login_challenge_token?: string;
  }>("login", request).body;
  if (secret === undefined) return first(answer?.session_token, "session");
  const second: VerifyTFARequest = {
    login_challenge_token: first(answer?.login_challenge_token, "challenge"),
    totp_code: totpCode(secret),
  };
  return first(
    anonymous.post<{ session_token?: string }>("login/tfa", second).body
      ?.session_token,
    "session after the second factor",
  );
}

function enroll(region: string, index: number): string {
  const api = hub(region, signIn(region, index));
  const started = api.post<StartTOTPEnrollmentResponse>(
    "start-totp-enrollment",
    {},
  ).body as StartTOTPEnrollmentResponse;
  const confirm: ConfirmTOTPEnrollmentRequest = {
    totp_enrollment_token: started.totp_enrollment_token,
    totp_code: totpCode(started.manual_entry_key),
  };
  api.post("confirm-totp-enrollment", confirm, { expect: [200, 201] });
  return started.manual_entry_key;
}

// The consumer Org publishes one Opening and assigns the agency to it.
function hotOpening(
  region: string,
  consumer: OrgAccount,
  agency: OrgAccount,
): number {
  const owner = orgsApi(region, first(consumer.users[0], "Org user").token);
  const provider = orgsApi(region, first(agency.users[0], "Org user").token);

  const draft: CreateListingRequest = {
    capability: "sourcing",
    headline: "Profiling sourcing",
    description: "We find candidates for profiling runs.",
    service: { worldwide: true, countries: [] },
    languages: ["en"],
  };
  const listing = provider.post<Listing>("create-listing", draft, {
    expect: 201,
  }).body as Listing;
  provider.post("publish-listing", {
    capability: listing.capability,
    version: listing.version,
  });
  const proposal: ProposeEngagementRequest = {
    provider_domain: agency.domain,
    capability: "sourcing",
  };
  const engagement = owner.post<Engagement>("propose-engagement", proposal, {
    expect: 201,
  }).body as Engagement;
  // The agency learns of the proposal from the workers.
  sleep(5);
  provider.post("accept-engagement", {
    engagement_id: engagement.id,
    version: 1,
  });
  sleep(5);

  const opening = createOpening(region, consumer, 0);
  const publish: RequestOpeningChangeRequest = {
    opening_number: opening.opening_number,
    version: opening.version,
    kind: "publish",
  };
  owner.post("request-opening-change", publish);
  owner.post("assign-opening-provider", {
    opening_number: opening.opening_number,
    engagement_id: engagement.id,
  });
  return opening.opening_number;
}

function createOpening(
  region: string,
  org: OrgAccount,
  index: number,
): OrgOpening {
  const owner = orgsApi(region, first(org.users[0], "Org user").token);
  const template = owner.post<PipelineTemplate>(
    "create-pipeline-template",
    {
      name: `Contention pipeline ${index} ${Date.now()}`,
      stages: [{ name: "Screen", kind: "review" }],
    } satisfies CreatePipelineTemplateRequest,
    { expect: 201 },
  ).body as PipelineTemplate;
  const request: CreateOpeningRequest = {
    content: openingContent(0, index),
    hiring_manager_email: first(org.users[0], "Org user").email,
    recruiter_email: first(org.users[1], "second Org user").email,
    team_member_emails: [],
    pipeline_template_id: template.id,
  };
  return owner.post<OrgOpening>("create-opening", request, { expect: 201 })
    .body as OrgOpening;
}

export function prepare(): Data {
  const region = first(
    stringEnv("CONTENTION_REGION", regions[0] ?? ""),
    "region",
  );
  const consumer = first(orgs(region)[0], "Org");
  const agency = first(orgs(region)[1], "second Org");
  const users = hubUsers(region);
  if (users.length <= totpUsers + followers) fail("too few Hub users");

  const opening = hotOpening(region, consumer, agency);
  const secrets: string[] = [];
  for (let index = users.length - totpUsers; index < users.length; index++) {
    secrets.push(enroll(region, index));
  }
  const author = first(users[0], "Hub user");
  for (let index = 1; index <= followers; index++) {
    const request: FollowUserRequest = { user: author.handle };
    hub(region, first(users[index], "Hub user").token).post(
      "follows/follow",
      request,
      { expect: [202, 204] },
    );
  }
  // A code must not be presented again within its step, and enrolling used one.
  sleep(31);
  return {
    region,
    opening,
    consumer: consumer.domain,
    agency: agency.domain,
    secrets,
  };
}

// Each iteration takes the next user that has no second factor.
function anyUser(region: string): HubUser {
  const users = hubUsers(region);
  const index = exec.scenario.iterationInTest % (users.length - totpUsers);
  return first(users[index], "Hub user");
}

/** Scenario 1: many Hub users apply to the one Opening. */
export function applyToHotOpening(data: Data): void {
  const request: ApplyToOpeningRequest = {
    domain: data.consumer,
    opening_number: data.opening,
    cover_note: "Applying during a contention run.",
  };
  // 409 when this user already applied.
  hub(data.region, anyUser(data.region).token).post(
    "apply-to-opening",
    request,
    { expect: [201, 202, 409] },
  );
}

/** Scenario 1, the other side: its Org creates Openings meanwhile. */
export function createBesideApplications(data: Data): void {
  createOpening(
    data.region,
    first(orgs(data.region)[0], "Org"),
    exec.scenario.iterationInTest + 1,
  );
}

/** Scenario 2: many Hub users send chat requests to the one agency. */
export function chatWithAgency(data: Data): void {
  const request: HubSendChatRequestRequest = {
    domain: data.consumer,
    opening_number: data.opening,
    agency_domain: data.agency,
  };
  // 409 when this user already asked.
  hub(data.region, anyUser(data.region).token).post(
    "send-chat-request",
    request,
    { expect: [200, 201, 409] },
  );
}

/** Scenario 3: users sign in with a second factor ... */
export function signInWithSecondFactor(data: Data): void {
  // Each user in turn, so no code is presented twice within its 30 s.
  const position = exec.scenario.iterationInTest % data.secrets.length;
  const index = hubUsers(data.region).length - totpUsers + position;
  signIn(data.region, index, data.secrets[position]);
}

/** ... while an author with many followers posts. */
export function postToFollowers(data: Data): void {
  const author = first(hubUsers(data.region)[0], "Hub user");
  const request: CreatePostRequest = {
    body: `Contention post ${exec.scenario.iterationInTest} at ${Date.now()}.`,
  };
  hub(data.region, author.token).post("posts/create", request, { expect: 201 });
}

/** Scenario 4: users accept invitations to the Org while others apply to it. */
export function acceptInvitation(data: Data): void {
  const tokens = first(orgs(data.region)[0]?.invitations, "invitations");
  const token = tokens[exec.scenario.iterationInTest];
  if (token === undefined) return;
  const request: AcceptInvitationRequest = {
    invitation_token: token,
    password: password(),
    preferred_language: "en-US",
  };
  orgsApi(data.region, "").post("accept-invitation", request, {
    expect: [200, 201],
  });
}

// The edge limits each address to 30 lookups a minute (CS-LOG-005), so these
// run slowly and accept the refusal.
export function findAccounts(data: Data): void {
  const users = hubUsers(data.region);
  const byEmail: FindHubAccountRequest = {
    email_address: hubEmail(
      data.region,
      exec.scenario.iterationInTest % users.length,
    ),
  };
  const answer = hub(data.region, "").post("find-hub-account", byEmail, {
    expect: [200, 429],
  });
  check(answer, { "the Hub lookup was not limited": (r) => r.status === 200 });
  const byDomain: FindOrgRequest = { domain: data.agency };
  orgsApi(data.region, "").post("find-org", byDomain, { expect: [200, 429] });
}

/**
 * An Opening search over every tenant. With fixed filters the answers of the
 * other tenants come from the cache; with a keyword each is asked.
 */
export function searchTenants(data: Data, cached: boolean): void {
  const request: SearchOpeningsRequest = {
    limit: 20,
    ...(cached ? {} : { keyword: "engineer" }),
  };
  hub(data.region, anyUser(data.region).token).post("search-openings", request);
}
