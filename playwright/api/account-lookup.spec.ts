import { spawn, spawnSync } from "node:child_process";
import { randomInt, randomUUID } from "node:crypto";
import type { APIRequestContext, APIResponse } from "@playwright/test";
import type { FindHubAccountResponse } from "typespec/hub/auth/account_lookup";
import type { FindOrgResponse } from "typespec/orgs/auth/account_lookup";
import { expectProblem, responseJSON } from "../lib/admin-api.ts";
import {
  cleanupHubIdempotency,
  cleanupHubSignupDomain,
  cleanupHubUser,
  globalSQLScalar,
  moveGlobalPrincipal,
  seedHubSignupDomain,
  sqlLiteral,
  type TestTenant,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { ciContainer } from "../lib/ci-stack.ts";
import { login, signup } from "../lib/hub-signup.ts";
import { cleanupOrg, OrgsAPI, signupOrg } from "../lib/orgs-api.ts";
import { apiOrigin, HUB_PORTAL, ORGS_PORTAL } from "../lib/portals.ts";

const unavailable = "vetchium-problem-details/account-lookup-unavailable";
// ind1 cannot reach the global directory in CI (config/ci/ind1.json).
const answering: TestTenant[] = ["sgp", "usa1", "deu"];

const lookups = [
  {
    name: "find-hub-account",
    path: "/api/hub/find-hub-account",
    encodedPath: "/api/hub/find%2Dhub%2Daccount",
    origin: HUB_PORTAL,
  },
  {
    name: "find-org",
    path: "/api/orgs/find-org",
    encodedPath: "/api/orgs/find%2Dorg",
    origin: ORGS_PORTAL,
  },
] as const;

function findHubAccount(
  request: APIRequestContext,
  tenant: TestTenant,
  email: string,
): Promise<APIResponse> {
  return request.post(`${apiOrigin(tenant)}/api/hub/find-hub-account`, {
    headers: { Origin: HUB_PORTAL },
    data: { email_address: email },
  });
}

function findOrg(
  request: APIRequestContext,
  tenant: TestTenant,
  domain: string,
): Promise<APIResponse> {
  return request.post(`${apiOrigin(tenant)}/api/orgs/find-org`, {
    headers: { Origin: ORGS_PORTAL },
    data: { domain },
  });
}

async function tenantOfAddress(
  request: APIRequestContext,
  tenant: TestTenant,
  email: string,
): Promise<string> {
  const response = await findHubAccount(request, tenant, email);
  expect(response.status()).toBe(200);
  return (await responseJSON<FindHubAccountResponse>(response)).tenant_id;
}

async function tenantOfDomain(response: APIResponse): Promise<string> {
  expect(response.status()).toBe(200);
  return (await responseJSON<FindOrgResponse>(response)).tenant_id;
}

/** Everything a caller can compare between two answers. */
async function shape(response: APIResponse) {
  const headers = response.headers();
  delete headers.date;
  delete headers["content-length"];
  const body = (await response.json()) as Record<string, unknown>;
  return { status: response.status(), headers, fields: Object.keys(body) };
}

function unknownAddress(): string {
  return `e2e+${randomUUID()}@nobody.example.test`;
}

function containerLog(service: string): string {
  const result = spawnSync("docker", ["logs", ciContainer(service)], {
    encoding: "utf8",
    maxBuffer: 256 * 1024 * 1024,
  });
  expect(result.status).toBe(0);
  return result.stdout + result.stderr;
}

interface RawRequest {
  method?: "POST" | "OPTIONS";
  path: string;
  origin: string;
  forwardedFor: string;
}

interface RawResponse {
  status: number;
  head: string;
}

/**
 * Sends `requests` to sgp on one connection from inside the edge container.
 * The edge network is the only one whose forwarding header sgp's Traefik
 * believes, so from there a test can give itself a client address. A POST
 * carries an empty object, which the API refuses without a directory read.
 */
function sendFromEdge(
  server: "traefik-sgp" | "127.0.0.1",
  requests: RawRequest[],
): Promise<RawResponse[]> {
  const stream = requests
    .map((request) => {
      const method = request.method ?? "POST";
      const body = method === "POST" ? "{}" : "";
      return [
        `${method} ${request.path} HTTP/1.1`,
        "Host: sgp.api.vetchium.localhost",
        `Origin: ${request.origin}`,
        `X-Forwarded-For: ${request.forwardedFor}`,
        "Access-Control-Request-Method: POST",
        "Content-Type: application/json",
        `Content-Length: ${body.length}`,
        "",
        body,
      ].join("\r\n");
    })
    .join("");
  return new Promise((resolve, reject) => {
    const child = spawn(
      "docker",
      ["exec", "-i", ciContainer("edge"), "nc", server, "80"],
      { stdio: ["pipe", "pipe", "inherit"] },
    );
    let output = "";
    child.stdout.setEncoding("utf8");
    child.stdout.on("data", (chunk: string) => {
      output += chunk;
      // Ending stdin half-closes the connection, which cancels a request
      // that is still being served; so wait for every answer first.
      if (output.split("HTTP/1.1 ").length - 1 === requests.length) {
        child.stdin.end();
      }
    });
    child.on("error", reject);
    child.on("close", () => {
      const responses = output
        .split(/(?=HTTP\/1\.1 \d{3} )/)
        .filter((part) => part.startsWith("HTTP/1.1 "))
        .map((part) => ({
          status: Number(part.slice(9, 12)),
          head: part.split("\r\n\r\n")[0]?.toLowerCase() ?? "",
        }));
      if (responses.length !== requests.length) {
        reject(
          new Error(`${responses.length} of ${requests.length} were answered`),
        );
        return;
      }
      resolve(responses);
    });
    child.stdin.write(stream);
  });
}

function clientAddress(block: "198.51.100" | "203.0.113"): string {
  return `${block}.${randomInt(1, 255)}`;
}

/** More than the CI burst of 300 and what refills while they are served. */
function flood(request: RawRequest): RawRequest[] {
  return Array.from({ length: 600 }, () => request);
}

test("a Hub lookup names the account's tenant, also while the address is pending", async ({
  request,
}) => {
  const domain = `e2e-${randomUUID()}.example.test`;
  const email = `e2e+${randomUUID()}@${domain}`;
  const keys: string[] = [];
  let did = "";
  try {
    seedHubSignupDomain(domain, "sgp");
    const user = await signup(request, "sgp", email, keys);
    did = user.hubUserDID;
    for (const asked of answering) {
      expect(await tenantOfAddress(request, asked, email)).toBe("sgp");
    }
    expect(
      await tenantOfAddress(request, "sgp", ` ${email.toUpperCase()} `),
    ).toBe("sgp");

    // Two different answers show that the directory, not the made-up choice,
    // decides. The claim is the one an unfinished email change holds.
    globalSQLScalar(`
      SET session_replication_role = replica;
      UPDATE vetchium.hub_account_email_claims
      SET state = 'pending_change', change_id = gen_random_uuid()
      WHERE hub_user_did = ${sqlLiteral(user.hubUserDID)}::uuid;
      SET session_replication_role = DEFAULT;
    `);
    moveGlobalPrincipal("hub", user.hubUserDID, "deu");
    for (const asked of answering) {
      expect(await tenantOfAddress(request, asked, email)).toBe("deu");
    }
    moveGlobalPrincipal("hub", user.hubUserDID, "sgp");

    const known = await findHubAccount(request, "sgp", email);
    const unknown = await findHubAccount(request, "sgp", unknownAddress());
    const knownShape = await shape(known);
    expect(knownShape).toEqual(await shape(unknown));
    expect(knownShape).toMatchObject({
      status: 200,
      headers: {
        "access-control-allow-origin": HUB_PORTAL,
        "cache-control": "no-store",
      },
      fields: ["tenant_id"],
    });
  } finally {
    if (did !== "") {
      globalSQLScalar(`
        SET session_replication_role = replica;
        UPDATE vetchium.hub_account_email_claims
        SET state = 'active', change_id = NULL
        WHERE hub_user_did = ${sqlLiteral(did)}::uuid;
        SET session_replication_role = DEFAULT;
      `);
    }
    cleanupHubUser(email);
    cleanupHubIdempotency(keys);
    cleanupHubSignupDomain(domain);
  }
});

test("during an email change both addresses find the account, and the current one signs in", async ({
  request,
}) => {
  const domain = `e2e-${randomUUID()}.example.test`;
  const current = `e2e+${randomUUID()}@${domain}`;
  const next = `e2e+${randomUUID()}@${domain}`;
  const keys: string[] = [];
  let did = "";
  let donorDID = "";
  try {
    seedHubSignupDomain(domain, "sgp");
    const user = await signup(request, "sgp", current, keys);
    did = user.hubUserDID;
    // A second account lends its claim, so that the directory holds for the
    // first one what an unfinished change holds: the current address and,
    // as a pending claim, the new one.
    donorDID = (await signup(request, "sgp", next, keys)).hubUserDID;
    globalSQLScalar(`
      SET session_replication_role = replica;
      UPDATE vetchium.hub_account_email_claims
      SET hub_user_did = ${sqlLiteral(did)}::uuid,
          state = 'pending_change', change_id = gen_random_uuid()
      WHERE hub_user_did = ${sqlLiteral(donorDID)}::uuid;
      SET session_replication_role = DEFAULT;
    `);

    moveGlobalPrincipal("hub", did, "deu");
    for (const address of [current, next]) {
      expect(await tenantOfAddress(request, "sgp", address)).toBe("deu");
    }
    moveGlobalPrincipal("hub", did, "sgp");
    for (const address of [current, next]) {
      expect(await tenantOfAddress(request, "sgp", address)).toBe("sgp");
    }
    await login(request, "sgp", current, user.password);
  } finally {
    if (donorDID !== "") {
      globalSQLScalar(`
        SET session_replication_role = replica;
        UPDATE vetchium.hub_account_email_claims
        SET hub_user_did = ${sqlLiteral(donorDID)}::uuid,
            state = 'active', change_id = NULL
        WHERE hub_user_did = ${sqlLiteral(did)}::uuid
          AND state = 'pending_change';
        SET session_replication_role = DEFAULT;
      `);
    }
    cleanupHubUser(current);
    cleanupHubUser(next);
    cleanupHubIdempotency(keys);
    cleanupHubSignupDomain(domain);
  }
});

test("an unknown address is answered like a known one, the same by every tenant", async ({
  request,
}) => {
  const chosen = new Set<string>();
  for (let i = 0; i < 24; i += 1) {
    const email = unknownAddress();
    const tenant = await tenantOfAddress(request, "sgp", email);
    chosen.add(tenant);
    for (const asked of answering) {
      expect(await tenantOfAddress(request, asked, email)).toBe(tenant);
    }
  }
  // The made-up tenant depends on the address.
  expect(chosen.size).toBeGreaterThan(1);
  for (const tenant of chosen) {
    expect(["sgp", "usa1", "deu", "ind1"]).toContain(tenant);
  }
});

test("an Org lookup names the tenant of an owned or released domain", async ({
  request,
}) => {
  const org = await signupOrg(new OrgsAPI(request, "sgp"));
  try {
    for (const asked of answering) {
      const response = await findOrg(request, asked, org.domain);
      expect(await tenantOfDomain(response)).toBe("sgp");
      expect(response.headers()["access-control-allow-origin"]).toBe(
        ORGS_PORTAL,
      );
      expect(response.headers()["cache-control"]).toBe("no-store");
    }

    globalSQLScalar(
      `UPDATE vetchium.org_domains SET released_at = now()
       WHERE domain = ${sqlLiteral(org.domain)}`,
    );
    const released = await findOrg(request, "usa1", org.domain);
    expect(await tenantOfDomain(released)).toBe("sgp");

    await expectProblem(
      await findOrg(request, "sgp", `nobody-${randomUUID()}.example.test`),
      404,
      "vetchium-problem-details/org-domain-unknown",
    );
  } finally {
    cleanupOrg(org.domain);
  }
});

test("the lookups refuse a malformed request", async ({ request }) => {
  for (const lookup of lookups) {
    const response = await request.post(`${apiOrigin("sgp")}${lookup.path}`, {
      data: {},
    });
    expect(response.status()).toBe(400);
    expect(await response.json()).toMatchObject({
      type: "vetchium-problem-details/validation-failed",
    });

    const unknownField = await request.post(
      `${apiOrigin("sgp")}${lookup.path}`,
      { data: { unexpected: true } },
    );
    expect(unknownField.status()).toBe(400);
    expect(await unknownField.json()).toMatchObject({
      type: "vetchium-problem-details/invalid-json",
    });
  }
});

test("a tenant that cannot reach the directory answers 503 for every lookup", async ({
  request,
}) => {
  const email = unknownAddress();
  const domain = `nobody-${randomUUID()}.example.test`;
  const hub = await findHubAccount(request, "ind1", email);
  expect(hub.headers()["access-control-allow-origin"]).toBe(HUB_PORTAL);
  await expectProblem(hub, 503, unavailable);
  const org = await findOrg(request, "ind1", domain);
  expect(org.headers()["access-control-allow-origin"]).toBe(ORGS_PORTAL);
  await expectProblem(org, 503, unavailable);

  // Neither the failure nor the ingress log names what was looked up.
  for (const service of ["hub-api-ind1", "traefik-ind1", "edge"]) {
    expect(containerLog(service)).not.toContain(email.split("@")[0]);
  }
  expect(containerLog("orgs-api-ind1")).not.toContain(domain);
});

for (const lookup of lookups) {
  test(`${lookup.name} is limited for each client address`, async () => {
    const first = clientAddress("198.51.100");
    const second = clientAddress("203.0.113");
    const post = { path: lookup.path, origin: lookup.origin };
    const flooded = 600;
    const encoded = 100;
    const responses = await sendFromEdge("traefik-sgp", [
      ...flood({ ...post, forwardedFor: first }),
      // A spelling that the API also routes is limited too.
      ...Array.from({ length: encoded }, () => ({
        ...post,
        path: lookup.encodedPath,
        forwardedFor: first,
      })),
      ...Array.from({ length: 10 }, () => ({
        ...post,
        method: "OPTIONS" as const,
        forwardedFor: first,
      })),
      { ...post, forwardedFor: second },
    ]);

    expect(responses[0]?.status).toBe(400);
    const limited = responses.slice(0, flooded).filter((r) => r.status === 429);
    expect(limited.length).toBeGreaterThan(0);
    expect(limited[0]?.head).toContain(
      `access-control-allow-origin: ${lookup.origin}`,
    );
    expect(
      responses
        .slice(flooded, flooded + encoded)
        .filter((r) => r.status === 429).length,
    ).toBeGreaterThan(0);
    for (const preflight of responses.slice(flooded + encoded, -1)) {
      expect(preflight.status).toBe(200);
    }
    // Another address has its own limit.
    expect(responses.at(-1)?.status).toBe(400);
  });

  test(`${lookup.name} does not count a preflight`, async () => {
    const address = clientAddress("203.0.113");
    const request = {
      path: lookup.path,
      origin: lookup.origin,
      forwardedFor: address,
    };
    const responses = await sendFromEdge("traefik-sgp", [
      ...flood({ ...request, method: "OPTIONS" }),
      request,
    ]);
    expect(responses.filter((r) => r.status === 200)).toHaveLength(600);
    expect(responses.at(-1)?.status).toBe(400);
  });

  // The edge believes no forwarding header, so these all count as the one
  // address that really connected to it.
  test(`${lookup.name} limit is not avoided by a forged forwarding header`, async () => {
    const responses = await sendFromEdge(
      "127.0.0.1",
      Array.from({ length: 600 }, (_, index) => ({
        path: lookup.path,
        origin: lookup.origin,
        forwardedFor: `10.99.${Math.floor(index / 250)}.${(index % 250) + 1}`,
      })),
    );
    expect(responses.filter((r) => r.status === 429).length).toBeGreaterThan(0);
  });
}
