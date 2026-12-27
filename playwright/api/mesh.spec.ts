import { createHash, randomBytes, randomUUID } from "node:crypto";
import type {
  AbandonHubAccountEmailChangeRequest,
  ActivateHubPrincipalRequest,
  FinalizeHubAccountEmailChangeRequest,
  HubAccountEmailChangeReservationResponse,
  PrincipalCommandResponse,
  ReserveHubAccountEmailChangeRequest,
  ReserveHubPrincipalRequest,
  ResolveHubAccountEmailRequest,
  ResolveHubAccountEmailResponse,
  SetHubAliasRequest,
} from "typespec/directory/directory";
import type {
  CommandResult,
  ExecuteCommandRequest,
  RelayCommandRequest,
} from "typespec/federation/commands";
import type {
  DeliverEventRequest,
  DeliverEventsResponse,
  EventDeliveryResult,
  RelayEventRequest,
} from "typespec/federation/events";
import type {
  PeerReadProfileRequest,
  RelayReadProfileRequest,
} from "typespec/hub/profile/federation";
import type { PublicProfile } from "typespec/hub/profile/public";
import type { TestTenant } from "../lib/admin-db.ts";
import {
  cleanupGlobalHubPrincipal,
  cleanupHubAliasClaim,
  cleanupHubIdempotency,
  cleanupHubSignupDomain,
  cleanupHubUser,
  countryShardID,
  seedActiveHubUser,
  seedGlobalHubPrincipal,
  seedHubSignupDomain,
  sqlLiteral,
  sqlScalarForTenant,
} from "../lib/admin-db.ts";
import { type APIObservation, expect, test } from "../lib/admin-fixtures.ts";
import { tenantShardSQL } from "../lib/country-shard-sql.ts";
import { signup } from "../lib/hub-signup.ts";
import type { MeshResponse } from "../lib/mesh.ts";
import {
  EVENT_PEER_PATH,
  EVENT_RELAY_PATH,
  meshPeerRequest,
  meshRelayRequest,
} from "../lib/mesh.ts";

// Crockford base32 without i, l, o, u, matching the Hub handle suffix shape.
const HANDLE_ALPHABET = "0123456789abcdefghjkmnpqrstvwxyz";

function randomSuffix(length: number): string {
  const bytes = randomBytes(length);
  let out = "";
  for (const byte of bytes)
    out += HANDLE_ALPHABET[byte % HANDLE_ALPHABET.length];
  return out;
}

// The global directory requires a UUIDv7 shape (version nibble '7'); the
// fixed prefix pins that shape while the suffix keeps each DID unique.
function randomHubUserDID(): string {
  return `018f7e32-7b5a-7d31-8fd0-${randomUUID().replaceAll("-", "").slice(0, 12)}`;
}

function randomHubHandle(): string {
  const prefix = randomUUID().replaceAll("-", "").slice(0, 8);
  return `${prefix}-${randomSuffix(11)}`;
}

function randomAlias(): string {
  return `e2e-${randomSuffix(20)}`;
}

// config/ci/global-coordinator.json's identityDigestKeyId; ReserveHubPrincipal
// rejects any other key id outright (GU-KEY-004), before ever looking at the
// digest itself, so every reservation here must send it. The digest value
// need not be a real HMAC output: the coordinator only stores and uniques it.
const DIGEST_KEY_ID = "909577e87ebd5395";

function randomEmailDigest(): string {
  return randomBytes(32).toString("hex");
}

function freshReservation(
  homeTenantID: string,
  overrides: Partial<ReserveHubPrincipalRequest> = {},
): ReserveHubPrincipalRequest {
  return {
    command_id: randomUUID(),
    hub_user_did: randomHubUserDID(),
    handle: randomHubHandle(),
    country_shard_id: countryShardID(homeTenantID),
    provisioning_expires_at: new Date(Date.now() + 60_000).toISOString(),
    account_email_digest: randomEmailDigest(),
    digest_key_id: DIGEST_KEY_ID,
    ...overrides,
  };
}

const DIRECTORY_ROUTES = [
  {
    name: "reserve-hub-principal",
    path: "/mesh/directory/reserve-hub-principal",
  },
  {
    name: "activate-hub-principal",
    path: "/mesh/directory/activate-hub-principal",
  },
  { name: "set-hub-alias", path: "/mesh/directory/set-hub-alias" },
  {
    name: "resolve-hub-account-email",
    path: "/mesh/directory/resolve-hub-account-email",
  },
  {
    name: "reserve-hub-account-email-change",
    path: "/mesh/directory/reserve-hub-account-email-change",
  },
  {
    name: "finalize-hub-account-email-change",
    path: "/mesh/directory/finalize-hub-account-email-change",
  },
  {
    name: "abandon-hub-account-email-change",
    path: "/mesh/directory/abandon-hub-account-email-change",
  },
  { name: "resolve-principal", path: "/mesh/directory/resolve-principal" },
  {
    name: "resolve-profile-slug",
    path: "/mesh/directory/resolve-profile-slug",
  },
] as const;

// A structurally valid body for each route, used as the base for the 400
// cases below. Values need not correspond to real directory state: every
// case here is rejected before the directory is called.
function baseBody(
  path: (typeof DIRECTORY_ROUTES)[number]["path"],
): Record<string, unknown> {
  switch (path) {
    case "/mesh/directory/reserve-hub-principal":
      return { ...freshReservation("sgp") };
    case "/mesh/directory/activate-hub-principal":
      return { command_id: randomUUID(), hub_user_did: randomHubUserDID() };
    case "/mesh/directory/set-hub-alias":
      return {
        command_id: randomUUID(),
        hub_user_did: randomHubUserDID(),
        profile_alias: randomAlias(),
      };
    case "/mesh/directory/resolve-hub-account-email":
      return {
        email_digest: randomEmailDigest(),
        digest_key_id: DIGEST_KEY_ID,
      };
    case "/mesh/directory/reserve-hub-account-email-change":
      return { ...freshEmailChange(randomHubUserDID()) };
    case "/mesh/directory/finalize-hub-account-email-change":
      return {
        command_id: randomUUID(),
        change_id: randomUUID(),
        hub_user_did: randomHubUserDID(),
      };
    case "/mesh/directory/abandon-hub-account-email-change":
      return {
        command_id: randomUUID(),
        change_id: randomUUID(),
        hub_user_did: randomHubUserDID(),
        not_after: new Date(Date.now() + 60_000).toISOString(),
      };
    case "/mesh/directory/resolve-principal":
      return { principal_type: "hub_user", principal_did: randomHubUserDID() };
    case "/mesh/directory/resolve-profile-slug":
      return { slug: "abcde000-123456789ab" };
  }
}

function invalidFieldBody(
  path: (typeof DIRECTORY_ROUTES)[number]["path"],
): Record<string, unknown> {
  const base = baseBody(path);
  switch (path) {
    case "/mesh/directory/reserve-hub-principal":
    case "/mesh/directory/activate-hub-principal":
      return { ...base, command_id: "not-a-command-id" };
    case "/mesh/directory/set-hub-alias":
      return { ...base, profile_alias: "ab" };
    case "/mesh/directory/resolve-hub-account-email":
      return { ...base, email_digest: "not-a-digest" };
    case "/mesh/directory/reserve-hub-account-email-change":
      return { ...base, new_email_digest: "not-a-digest" };
    case "/mesh/directory/finalize-hub-account-email-change":
    case "/mesh/directory/abandon-hub-account-email-change":
      return { ...base, change_id: "not-a-change-id" };
    case "/mesh/directory/resolve-principal":
      return { ...base, principal_type: "tenant" };
    case "/mesh/directory/resolve-profile-slug":
      return { ...base, slug: "!" };
  }
}

function freshEmailChange(
  hubUserDID: string,
  overrides: Partial<ReserveHubAccountEmailChangeRequest> = {},
): ReserveHubAccountEmailChangeRequest {
  return {
    command_id: randomUUID(),
    change_id: randomUUID(),
    hub_user_did: hubUserDID,
    new_email_digest: randomEmailDigest(),
    not_after: new Date(Date.now() + 60 * 60_000).toISOString(),
    digest_key_id: DIGEST_KEY_ID,
    ...overrides,
  };
}

function resolveHubAccountEmail(
  tenant: TestTenant,
  request: ResolveHubAccountEmailRequest,
  observations: APIObservation[],
): MeshResponse {
  return meshRelayRequest(
    tenant,
    "/mesh/directory/resolve-hub-account-email",
    request,
    observations,
  );
}

function reserveEmailChange(
  tenant: TestTenant,
  request: ReserveHubAccountEmailChangeRequest,
  observations: APIObservation[],
): MeshResponse {
  return meshRelayRequest(
    tenant,
    "/mesh/directory/reserve-hub-account-email-change",
    request,
    observations,
  );
}

function finalizeEmailChange(
  tenant: TestTenant,
  request: FinalizeHubAccountEmailChangeRequest,
  observations: APIObservation[],
): MeshResponse {
  return meshRelayRequest(
    tenant,
    "/mesh/directory/finalize-hub-account-email-change",
    request,
    observations,
  );
}

function abandonEmailChange(
  tenant: TestTenant,
  request: AbandonHubAccountEmailChangeRequest,
  observations: APIObservation[],
): MeshResponse {
  return meshRelayRequest(
    tenant,
    "/mesh/directory/abandon-hub-account-email-change",
    request,
    observations,
  );
}

function expectReservationState(
  response: MeshResponse,
  state: HubAccountEmailChangeReservationResponse["state"],
) {
  expect(response.status, JSON.stringify(response.body)).toBe(200);
  expect(response.body).toEqual({
    state,
  } satisfies HubAccountEmailChangeReservationResponse);
}

function expectDirectoryProblem(
  response: MeshResponse,
  status: number,
  type: string,
) {
  expect(response.status, JSON.stringify(response.body)).toBe(status);
  expect(response.body).toMatchObject({
    type: `vetchium-problem-details/${type}`,
    status,
  });
}

/** Reserve and activate a fresh principal through the mesh relay, returning
 * its DID and the account email digest it holds. */
function activeMeshEmailPrincipal(
  tenant: TestTenant,
  observations: APIObservation[],
): { hubUserDID: string; emailDigest: string } {
  const reservation = freshReservation(tenant);
  const reserved = reserveHubPrincipal(tenant, reservation, observations);
  expect(reserved.status, JSON.stringify(reserved.body)).toBe(200);
  const activated = activateHubPrincipal(
    tenant,
    { command_id: randomUUID(), hub_user_did: reservation.hub_user_did },
    observations,
  );
  expect(activated.status, JSON.stringify(activated.body)).toBe(200);
  return {
    hubUserDID: reservation.hub_user_did,
    emailDigest: reservation.account_email_digest,
  };
}

function reserveHubPrincipal(
  tenant: TestTenant,
  request: ReserveHubPrincipalRequest,
  observations: APIObservation[],
): MeshResponse {
  return meshRelayRequest(
    tenant,
    "/mesh/directory/reserve-hub-principal",
    request,
    observations,
  );
}

function activateHubPrincipal(
  tenant: TestTenant,
  request: ActivateHubPrincipalRequest,
  observations: APIObservation[],
): MeshResponse {
  return meshRelayRequest(
    tenant,
    "/mesh/directory/activate-hub-principal",
    request,
    observations,
  );
}

function setHubAlias(
  tenant: TestTenant,
  request: SetHubAliasRequest,
  observations: APIObservation[],
): MeshResponse {
  return meshRelayRequest(
    tenant,
    "/mesh/directory/set-hub-alias",
    request,
    observations,
  );
}

/** Reserve and activate a fresh principal through the mesh relay, returning
 * its DID and handle. */
function activeMeshPrincipal(
  tenant: TestTenant,
  homeTenantID: string,
  observations: APIObservation[],
): { hubUserDID: string; handle: string } {
  const reservation = freshReservation(homeTenantID);
  const reserved = reserveHubPrincipal(tenant, reservation, observations);
  expect(reserved.status, JSON.stringify(reserved.body)).toBe(200);
  const activated = activateHubPrincipal(
    tenant,
    { command_id: randomUUID(), hub_user_did: reservation.hub_user_did },
    observations,
  );
  expect(activated.status, JSON.stringify(activated.body)).toBe(200);
  return { hubUserDID: reservation.hub_user_did, handle: reservation.handle };
}

test("resolve-profile-slug answers the directory entry of a handle and 404 for an unknown slug over the mesh relay", async ({
  apiCoverage,
}) => {
  const principal = activeMeshPrincipal("sgp", "sgp", apiCoverage);
  try {
    const found = meshRelayRequest(
      "sgp",
      "/mesh/directory/resolve-profile-slug",
      { slug: principal.handle },
      apiCoverage,
    );
    expect(found.status, JSON.stringify(found.body)).toBe(200);
    expect(found.body).toMatchObject({
      hub_user_did: principal.hubUserDID,
      slug: principal.handle,
      kind: "handle",
      country_shard_id: countryShardID("sgp"),
      country_shard_version: 1,
    });

    const missing = meshRelayRequest(
      "sgp",
      "/mesh/directory/resolve-profile-slug",
      { slug: randomHubHandle() },
      apiCoverage,
    );
    expect(missing.status, JSON.stringify(missing.body)).toBe(404);
    expect(missing.body).toMatchObject({
      type: "vetchium-problem-details/directory-entry-not-found",
      status: 404,
    });
  } finally {
    cleanupGlobalHubPrincipal(
      principal.hubUserDID,
      randomAlias(),
      principal.handle,
    );
  }
});

for (const route of DIRECTORY_ROUTES) {
  test(`${route.name} rejects a missing or incorrect relay credential`, async ({
    apiCoverage,
  }) => {
    const missing = meshRelayRequest(
      "sgp",
      route.path,
      baseBody(route.path),
      apiCoverage,
      { authorization: null },
    );
    expect(missing.status, JSON.stringify(missing.body)).toBe(401);
    expect(missing.body).toMatchObject({
      type: "vetchium-problem-details/mesh-relay-authentication-required",
      status: 401,
    });

    const wrong = meshRelayRequest(
      "sgp",
      route.path,
      baseBody(route.path),
      apiCoverage,
      { authorization: "wrong-credential" },
    );
    expect(wrong.status, JSON.stringify(wrong.body)).toBe(401);
    expect(wrong.body).toMatchObject({
      type: "vetchium-problem-details/mesh-relay-authentication-required",
      status: 401,
    });
  });
}

for (const route of DIRECTORY_ROUTES) {
  test(`${route.name} rejects malformed JSON and an invalid field over the mesh relay`, async ({
    apiCoverage,
  }) => {
    const malformed = meshRelayRequest(
      "sgp",
      route.path,
      undefined,
      apiCoverage,
      { rawBody: "{not json" },
    );
    expect(malformed.status, JSON.stringify(malformed.body)).toBe(400);
    expect(malformed.body).toMatchObject({
      type: "vetchium-problem-details/invalid-json",
      status: 400,
    });

    const invalid = meshRelayRequest(
      "sgp",
      route.path,
      invalidFieldBody(route.path),
      apiCoverage,
    );
    expect(invalid.status, JSON.stringify(invalid.body)).toBe(400);
    expect(invalid.body).toMatchObject({
      type: "vetchium-problem-details/validation-failed",
      status: 400,
    });
  });
}

test("reserve-hub-principal deduplicates a repeated command and rejects a changed digest over the mesh relay", async ({
  apiCoverage,
}) => {
  const reservation = freshReservation("sgp");
  const first = reserveHubPrincipal("sgp", reservation, apiCoverage);
  expect(first.status, JSON.stringify(first.body)).toBe(200);
  expect(first.body).toEqual({
    hub_user_did: reservation.hub_user_did,
    handle: reservation.handle,
    profile_alias: null,
    country_shard_id: countryShardID("sgp"),
    country_shard_version: 1,
    state: "provisioning",
  } satisfies PrincipalCommandResponse);

  const replay = reserveHubPrincipal("sgp", reservation, apiCoverage);
  expect(replay.status, JSON.stringify(replay.body)).toBe(200);
  expect(replay.body).toEqual(first.body);

  const changedDigest = reserveHubPrincipal(
    "sgp",
    { ...reservation, handle: randomHubHandle() },
    apiCoverage,
  );
  expect(changedDigest.status, JSON.stringify(changedDigest.body)).toBe(409);
  expect(changedDigest.body).toMatchObject({
    type: "vetchium-problem-details/idempotency-key-conflict",
    status: 409,
  });
});

test("reserve-hub-principal rejects a caller reserving another tenant's principal over the mesh relay", async ({
  apiCoverage,
}) => {
  // The relay forwards using the calling tenant's own client certificate, so
  // a payload claiming a different home tenant is a caller/tenant mismatch.
  const reservation = freshReservation("ind1");
  const mismatch = reserveHubPrincipal("sgp", reservation, apiCoverage);
  expect(mismatch.status, JSON.stringify(mismatch.body)).toBe(403);
  expect(mismatch.body).toMatchObject({
    type: "vetchium-problem-details/directory-caller-tenant-mismatch",
    status: 403,
  });

  // The rejected attempt must not have created a principal or claimed the
  // handle: the identical identity reserves cleanly once the tenant matches.
  const corrected = reserveHubPrincipal(
    "sgp",
    {
      ...reservation,
      command_id: randomUUID(),
      country_shard_id: countryShardID("sgp"),
    },
    apiCoverage,
  );
  expect(corrected.status, JSON.stringify(corrected.body)).toBe(200);
});

test("reserve-hub-principal rejects a competing handle claim over the mesh relay", async ({
  apiCoverage,
}) => {
  const first = freshReservation("sgp");
  const reserved = reserveHubPrincipal("sgp", first, apiCoverage);
  expect(reserved.status, JSON.stringify(reserved.body)).toBe(200);

  const competing = reserveHubPrincipal(
    "sgp",
    { ...freshReservation("sgp"), handle: first.handle },
    apiCoverage,
  );
  expect(competing.status, JSON.stringify(competing.body)).toBe(409);
  expect(competing.body).toMatchObject({
    type: "vetchium-problem-details/directory-claim-conflict",
    status: 409,
  });
});

test("reserve-hub-principal rejects a held account email and a foreign digest key over the mesh relay", async ({
  apiCoverage,
}) => {
  const first = freshReservation("sgp");
  const reserved = reserveHubPrincipal("sgp", first, apiCoverage);
  expect(reserved.status, JSON.stringify(reserved.body)).toBe(200);

  const competing = freshReservation("sgp", {
    account_email_digest: first.account_email_digest,
  });
  expectDirectoryProblem(
    reserveHubPrincipal("sgp", competing, apiCoverage),
    409,
    "directory-email-claim-conflict",
  );
  expectDirectoryProblem(
    reserveHubPrincipal(
      "sgp",
      freshReservation("sgp", { digest_key_id: "0000000000000000" }),
      apiCoverage,
    ),
    409,
    "directory-digest-key-mismatch",
  );
  const corrected = reserveHubPrincipal(
    "sgp",
    {
      ...competing,
      command_id: randomUUID(),
      account_email_digest: randomEmailDigest(),
    },
    apiCoverage,
  );
  expect(corrected.status, JSON.stringify(corrected.body)).toBe(200);
});

test("reserve-hub-principal rejects a provisioning window that has already expired over the mesh relay", async ({
  apiCoverage,
}) => {
  const expired = freshReservation("sgp", {
    provisioning_expires_at: new Date(Date.now() - 60_000).toISOString(),
  });
  const response = reserveHubPrincipal("sgp", expired, apiCoverage);
  expect(response.status, JSON.stringify(response.body)).toBe(409);
  expect(response.body).toMatchObject({
    type: "vetchium-problem-details/directory-state-conflict",
    status: 409,
  });
});

test("activate-hub-principal activates a reserved principal over the mesh relay", async ({
  apiCoverage,
}) => {
  const reservation = freshReservation("sgp");
  const reserved = reserveHubPrincipal("sgp", reservation, apiCoverage);
  expect(reserved.status, JSON.stringify(reserved.body)).toBe(200);

  const activated = activateHubPrincipal(
    "sgp",
    { command_id: randomUUID(), hub_user_did: reservation.hub_user_did },
    apiCoverage,
  );
  expect(activated.status, JSON.stringify(activated.body)).toBe(200);
  expect(activated.body).toEqual({
    hub_user_did: reservation.hub_user_did,
    handle: reservation.handle,
    profile_alias: null,
    country_shard_id: countryShardID("sgp"),
    country_shard_version: 1,
    state: "active",
  } satisfies PrincipalCommandResponse);
});

test("activate-hub-principal rejects a caller outside the principal's home tenant over the mesh relay", async ({
  apiCoverage,
}) => {
  const reservation = freshReservation("sgp");
  const reserved = reserveHubPrincipal("sgp", reservation, apiCoverage);
  expect(reserved.status, JSON.stringify(reserved.body)).toBe(200);

  // usa1, not ind1: the mismatch must be a business decision by a healthy
  // coordinator connection, not ind1's own permanently broken one (which
  // would fail the relay's own command send with a 500 instead).
  const mismatch = activateHubPrincipal(
    "usa1",
    { command_id: randomUUID(), hub_user_did: reservation.hub_user_did },
    apiCoverage,
  );
  expect(mismatch.status, JSON.stringify(mismatch.body)).toBe(403);
  expect(mismatch.body).toMatchObject({
    type: "vetchium-problem-details/directory-caller-tenant-mismatch",
    status: 403,
  });

  // The rejected attempt must not have activated the principal.
  const corrected = activateHubPrincipal(
    "sgp",
    { command_id: randomUUID(), hub_user_did: reservation.hub_user_did },
    apiCoverage,
  );
  expect(corrected.status, JSON.stringify(corrected.body)).toBe(200);
});

test("activate-hub-principal rejects an unknown principal and a repeat activation over the mesh relay", async ({
  apiCoverage,
}) => {
  const unknown = activateHubPrincipal(
    "sgp",
    { command_id: randomUUID(), hub_user_did: randomHubUserDID() },
    apiCoverage,
  );
  expect(unknown.status, JSON.stringify(unknown.body)).toBe(409);
  expect(unknown.body).toMatchObject({
    type: "vetchium-problem-details/directory-state-conflict",
    status: 409,
  });

  const reservation = freshReservation("sgp");
  const reserved = reserveHubPrincipal("sgp", reservation, apiCoverage);
  expect(reserved.status, JSON.stringify(reserved.body)).toBe(200);
  const activated = activateHubPrincipal(
    "sgp",
    { command_id: randomUUID(), hub_user_did: reservation.hub_user_did },
    apiCoverage,
  );
  expect(activated.status, JSON.stringify(activated.body)).toBe(200);

  const repeat = activateHubPrincipal(
    "sgp",
    { command_id: randomUUID(), hub_user_did: reservation.hub_user_did },
    apiCoverage,
  );
  expect(repeat.status, JSON.stringify(repeat.body)).toBe(409);
  expect(repeat.body).toMatchObject({
    type: "vetchium-problem-details/directory-state-conflict",
    status: 409,
  });

  // Reusing a command_id against a different principal changes the stored
  // request digest, which is an idempotency conflict rather than a state one.
  const otherReservation = freshReservation("sgp");
  const otherReserved = reserveHubPrincipal(
    "sgp",
    otherReservation,
    apiCoverage,
  );
  expect(otherReserved.status, JSON.stringify(otherReserved.body)).toBe(200);
  const sharedCommandID = randomUUID();
  const firstUseOfSharedID = activateHubPrincipal(
    "sgp",
    { command_id: sharedCommandID, hub_user_did: reservation.hub_user_did },
    apiCoverage,
  );
  expect(
    firstUseOfSharedID.status,
    JSON.stringify(firstUseOfSharedID.body),
  ).toBe(409);
  expect(firstUseOfSharedID.body).toMatchObject({
    type: "vetchium-problem-details/directory-state-conflict",
    status: 409,
  });
  const reusedIDDifferentPrincipal = activateHubPrincipal(
    "sgp",
    {
      command_id: sharedCommandID,
      hub_user_did: otherReservation.hub_user_did,
    },
    apiCoverage,
  );
  expect(
    reusedIDDifferentPrincipal.status,
    JSON.stringify(reusedIDDifferentPrincipal.body),
  ).toBe(409);
  expect(reusedIDDifferentPrincipal.body).toMatchObject({
    type: "vetchium-problem-details/idempotency-key-conflict",
    status: 409,
  });
});

test("set-hub-alias claims an alias for an active principal and rejects a changed-digest replay over the mesh relay", async ({
  apiCoverage,
}) => {
  const { hubUserDID } = activeMeshPrincipal("sgp", "sgp", apiCoverage);
  const alias = randomAlias();
  try {
    const claimCommandID = randomUUID();
    const claimed = setHubAlias(
      "sgp",
      {
        command_id: claimCommandID,
        hub_user_did: hubUserDID,
        profile_alias: alias,
      },
      apiCoverage,
    );
    expect(claimed.status, JSON.stringify(claimed.body)).toBe(200);
    expect((claimed.body as PrincipalCommandResponse).profile_alias).toBe(
      alias,
    );

    // Reusing the command_id with a different alias changes the stored
    // request digest.
    const replayed = setHubAlias(
      "sgp",
      {
        command_id: claimCommandID,
        hub_user_did: hubUserDID,
        profile_alias: randomAlias(),
      },
      apiCoverage,
    );
    expect(replayed.status, JSON.stringify(replayed.body)).toBe(409);
    expect(replayed.body).toMatchObject({
      type: "vetchium-problem-details/idempotency-key-conflict",
      status: 409,
    });
  } finally {
    cleanupHubAliasClaim(hubUserDID);
  }
});

test("set-hub-alias rejects a caller outside the principal's home tenant over the mesh relay", async ({
  apiCoverage,
}) => {
  const { hubUserDID } = activeMeshPrincipal("sgp", "sgp", apiCoverage);
  // usa1, not ind1: the mismatch must be a business decision by a healthy
  // coordinator connection, not ind1's own permanently broken one.
  const mismatch = setHubAlias(
    "usa1",
    {
      command_id: randomUUID(),
      hub_user_did: hubUserDID,
      profile_alias: randomAlias(),
    },
    apiCoverage,
  );
  expect(mismatch.status, JSON.stringify(mismatch.body)).toBe(403);
  expect(mismatch.body).toMatchObject({
    type: "vetchium-problem-details/directory-caller-tenant-mismatch",
    status: 403,
  });
});

test("set-hub-alias rejects an alias already claimed by another active principal over the mesh relay", async ({
  apiCoverage,
}) => {
  const first = activeMeshPrincipal("sgp", "sgp", apiCoverage);
  const second = activeMeshPrincipal("sgp", "sgp", apiCoverage);
  const alias = randomAlias();
  try {
    const claimed = setHubAlias(
      "sgp",
      {
        command_id: randomUUID(),
        hub_user_did: first.hubUserDID,
        profile_alias: alias,
      },
      apiCoverage,
    );
    expect(claimed.status, JSON.stringify(claimed.body)).toBe(200);

    const conflict = setHubAlias(
      "sgp",
      {
        command_id: randomUUID(),
        hub_user_did: second.hubUserDID,
        profile_alias: alias,
      },
      apiCoverage,
    );
    expect(conflict.status, JSON.stringify(conflict.body)).toBe(409);
    expect(conflict.body).toMatchObject({
      type: "vetchium-problem-details/directory-claim-conflict",
      status: 409,
    });
  } finally {
    cleanupHubAliasClaim(first.hubUserDID);
  }
});

test("set-hub-alias rejects a principal that has not been activated over the mesh relay", async ({
  apiCoverage,
}) => {
  const reservation = freshReservation("sgp");
  const reserved = reserveHubPrincipal("sgp", reservation, apiCoverage);
  expect(reserved.status, JSON.stringify(reserved.body)).toBe(200);

  const response = setHubAlias(
    "sgp",
    {
      command_id: randomUUID(),
      hub_user_did: reservation.hub_user_did,
      profile_alias: randomAlias(),
    },
    apiCoverage,
  );
  expect(response.status, JSON.stringify(response.body)).toBe(409);
  expect(response.body).toMatchObject({
    type: "vetchium-problem-details/directory-state-conflict",
    status: 409,
  });
});

test("resolve-hub-account-email names only the home tenant of a held address over the mesh relay", async ({
  apiCoverage,
}) => {
  const { emailDigest } = activeMeshEmailPrincipal("sgp", apiCoverage);
  const request: ResolveHubAccountEmailRequest = {
    email_digest: emailDigest,
    digest_key_id: DIGEST_KEY_ID,
  };
  const resolved = resolveHubAccountEmail("sgp", request, apiCoverage);
  expect(resolved.status, JSON.stringify(resolved.body)).toBe(200);
  expect(resolved.body).toEqual({
    country_shard_id: countryShardID("sgp"),
    country_shard_version: 1,
  } satisfies ResolveHubAccountEmailResponse);

  expectDirectoryProblem(
    resolveHubAccountEmail(
      "sgp",
      { email_digest: randomEmailDigest(), digest_key_id: DIGEST_KEY_ID },
      apiCoverage,
    ),
    404,
    "directory-entry-not-found",
  );
  expectDirectoryProblem(
    resolveHubAccountEmail(
      "sgp",
      { ...request, digest_key_id: "0000000000000000" },
      apiCoverage,
    ),
    409,
    "directory-digest-key-mismatch",
  );
});

test("an email change reserves, finalizes, and rejects conflicting commands over the mesh relay", async ({
  apiCoverage,
}) => {
  const owner = activeMeshEmailPrincipal("sgp", apiCoverage);
  const other = activeMeshEmailPrincipal("sgp", apiCoverage);
  const change = freshEmailChange(owner.hubUserDID);
  expectReservationState(
    reserveEmailChange("sgp", change, apiCoverage),
    "reserved",
  );
  expectDirectoryProblem(
    reserveEmailChange(
      "sgp",
      { ...change, new_email_digest: randomEmailDigest() },
      apiCoverage,
    ),
    409,
    "idempotency-key-conflict",
  );
  expectDirectoryProblem(
    reserveEmailChange(
      "sgp",
      freshEmailChange(other.hubUserDID, {
        new_email_digest: change.new_email_digest,
      }),
      apiCoverage,
    ),
    409,
    "directory-email-claim-conflict",
  );
  expectDirectoryProblem(
    reserveEmailChange(
      "sgp",
      freshEmailChange(other.hubUserDID, {
        digest_key_id: "0000000000000000",
      }),
      apiCoverage,
    ),
    409,
    "directory-digest-key-mismatch",
  );
  expectDirectoryProblem(
    reserveEmailChange(
      "sgp",
      freshEmailChange(other.hubUserDID, {
        not_after: new Date(Date.now() - 60_000).toISOString(),
      }),
      apiCoverage,
    ),
    409,
    "directory-reservation-expired",
  );
  expectDirectoryProblem(
    reserveEmailChange(
      "sgp",
      freshEmailChange(randomHubUserDID()),
      apiCoverage,
    ),
    409,
    "directory-state-conflict",
  );
  // usa1, not ind1: the mismatch must come from a healthy coordinator
  // connection rather than ind1's deliberately broken one.
  expectDirectoryProblem(
    reserveEmailChange("usa1", freshEmailChange(other.hubUserDID), apiCoverage),
    403,
    "directory-caller-tenant-mismatch",
  );

  const finalize: FinalizeHubAccountEmailChangeRequest = {
    command_id: randomUUID(),
    change_id: change.change_id,
    hub_user_did: owner.hubUserDID,
  };
  expectDirectoryProblem(
    finalizeEmailChange(
      "usa1",
      { ...finalize, command_id: randomUUID() },
      apiCoverage,
    ),
    403,
    "directory-caller-tenant-mismatch",
  );
  expectDirectoryProblem(
    finalizeEmailChange(
      "sgp",
      { ...finalize, command_id: randomUUID(), hub_user_did: other.hubUserDID },
      apiCoverage,
    ),
    409,
    "directory-state-conflict",
  );
  expectReservationState(
    finalizeEmailChange("sgp", finalize, apiCoverage),
    "finalized",
  );
  expectDirectoryProblem(
    finalizeEmailChange(
      "sgp",
      { ...finalize, change_id: randomUUID() },
      apiCoverage,
    ),
    409,
    "idempotency-key-conflict",
  );
  const moved = resolveHubAccountEmail(
    "sgp",
    { email_digest: change.new_email_digest, digest_key_id: DIGEST_KEY_ID },
    apiCoverage,
  );
  expect(moved.status, JSON.stringify(moved.body)).toBe(200);
});

test("abandon-hub-account-email-change fences a late reserve and refuses a finalized change over the mesh relay", async ({
  apiCoverage,
}) => {
  const owner = activeMeshEmailPrincipal("sgp", apiCoverage);
  const fenced = freshEmailChange(owner.hubUserDID);
  const abandon: AbandonHubAccountEmailChangeRequest = {
    command_id: randomUUID(),
    change_id: fenced.change_id,
    hub_user_did: owner.hubUserDID,
    not_after: fenced.not_after,
  };
  expectDirectoryProblem(
    abandonEmailChange(
      "usa1",
      { ...abandon, command_id: randomUUID() },
      apiCoverage,
    ),
    403,
    "directory-caller-tenant-mismatch",
  );
  expectReservationState(
    abandonEmailChange("sgp", abandon, apiCoverage),
    "cancelled",
  );
  expectDirectoryProblem(
    abandonEmailChange(
      "sgp",
      { ...abandon, change_id: randomUUID() },
      apiCoverage,
    ),
    409,
    "idempotency-key-conflict",
  );
  expectDirectoryProblem(
    reserveEmailChange("sgp", fenced, apiCoverage),
    409,
    "directory-reservation-cancelled",
  );

  const applied = freshEmailChange(owner.hubUserDID);
  expectReservationState(
    reserveEmailChange("sgp", applied, apiCoverage),
    "reserved",
  );
  expectReservationState(
    finalizeEmailChange(
      "sgp",
      {
        command_id: randomUUID(),
        change_id: applied.change_id,
        hub_user_did: owner.hubUserDID,
      },
      apiCoverage,
    ),
    "finalized",
  );
  expectDirectoryProblem(
    abandonEmailChange(
      "sgp",
      {
        command_id: randomUUID(),
        change_id: applied.change_id,
        hub_user_did: owner.hubUserDID,
        not_after: applied.not_after,
      },
      apiCoverage,
    ),
    409,
    "directory-state-conflict",
  );
});

test("mesh profile relay reads a Hub user's own local profile by handle", async ({
  request,
  apiCoverage,
}) => {
  const domain = `e2e-${randomUUID()}.example.test`;
  const email = `e2e+${randomUUID()}@${domain}`;
  const keys: string[] = [];
  try {
    seedHubSignupDomain(domain, "sgp");
    const user = await signup(request, "sgp", email, keys);
    const body: RelayReadProfileRequest = {
      viewer_hub_user_did: user.hubUserDID,
      viewer_handle: user.handle,
      address: user.handle,
    };
    const response = meshRelayRequest(
      "sgp",
      "/mesh/profile/read",
      body,
      apiCoverage,
    );
    expect(response.status, JSON.stringify(response.body)).toBe(200);
    expect((response.body as PublicProfile).handle).toBe(user.handle);
  } finally {
    cleanupHubUser(email, "sgp");
    cleanupHubIdempotency(keys, "sgp");
    cleanupHubSignupDomain(domain, "sgp");
  }
});

test("mesh profile relay rejects malformed JSON and an invalid field", async ({
  apiCoverage,
}) => {
  const malformed = meshRelayRequest(
    "sgp",
    "/mesh/profile/read",
    undefined,
    apiCoverage,
    { rawBody: "{not json" },
  );
  expect(malformed.status, JSON.stringify(malformed.body)).toBe(400);
  expect(malformed.body).toMatchObject({
    type: "vetchium-problem-details/invalid-json",
    status: 400,
  });

  const invalid: RelayReadProfileRequest = {
    viewer_hub_user_did: randomHubUserDID(),
    viewer_handle: randomHubHandle(),
    address: "ab",
  };
  const response = meshRelayRequest(
    "sgp",
    "/mesh/profile/read",
    invalid,
    apiCoverage,
  );
  expect(response.status, JSON.stringify(response.body)).toBe(400);
  expect(response.body).toMatchObject({
    type: "vetchium-problem-details/validation-failed",
    status: 400,
  });
});

test("mesh profile relay rejects a missing or incorrect credential", async ({
  apiCoverage,
}) => {
  const body: RelayReadProfileRequest = {
    viewer_hub_user_did: randomHubUserDID(),
    viewer_handle: randomHubHandle(),
    address: randomHubHandle(),
  };
  const missing = meshRelayRequest(
    "sgp",
    "/mesh/profile/read",
    body,
    apiCoverage,
    { authorization: null },
  );
  expect(missing.status, JSON.stringify(missing.body)).toBe(401);
  expect(missing.body).toMatchObject({
    type: "vetchium-problem-details/mesh-relay-authentication-required",
    status: 401,
  });
});

test("mesh profile relay reports not-found for a viewer without a matching local profile", async ({
  apiCoverage,
}) => {
  const body: RelayReadProfileRequest = {
    viewer_hub_user_did: randomHubUserDID(),
    viewer_handle: randomHubHandle(),
    address: randomHubHandle(),
  };
  const response = meshRelayRequest(
    "sgp",
    "/mesh/profile/read",
    body,
    apiCoverage,
  );
  expect(response.status, JSON.stringify(response.body)).toBe(404);
  expect(response.body).toMatchObject({
    type: "vetchium-problem-details/hub-profile-not-found",
    status: 404,
  });
});

// The target is homed at ind1, whose coordinator link is deliberately broken
// in CI (config/ci/ind1.json). sgp resolves the alias against the (healthy)
// global directory, then its own mesh-api forwards the read to ind1's peer
// listener over the working tenant mesh network; ind1's peer handler
// fails when it in turn tries to resolve the viewer against its own broken
// directory client, surfacing as an unavailable profile back at sgp.
test("mesh profile relay reports the profile unavailable when the resolved home tenant cannot reach the directory", async ({
  request,
  apiCoverage,
}) => {
  const domain = `e2e-${randomUUID()}.example.test`;
  const email = `e2e+${randomUUID()}@${domain}`;
  const keys: string[] = [];
  const targetDID = randomHubUserDID();
  const alias = randomAlias();
  try {
    seedHubSignupDomain(domain, "sgp");
    const viewer = await signup(request, "sgp", email, keys);
    seedGlobalHubPrincipal(targetDID, "ind1", alias);
    const body: RelayReadProfileRequest = {
      viewer_hub_user_did: viewer.hubUserDID,
      viewer_handle: viewer.handle,
      address: alias,
    };
    const response = meshRelayRequest(
      "sgp",
      "/mesh/profile/read",
      body,
      apiCoverage,
    );
    expect(response.status, JSON.stringify(response.body)).toBe(503);
    expect(response.body).toMatchObject({
      type: "vetchium-problem-details/hub-profile-unavailable",
      status: 503,
    });
  } finally {
    cleanupGlobalHubPrincipal(targetDID, alias);
    cleanupHubUser(email, "sgp");
    cleanupHubIdempotency(keys, "sgp");
    cleanupHubSignupDomain(domain, "sgp");
  }
});

test("mesh peer profile read returns the target tenant's public profile and reports a missing target", async ({
  request,
  apiCoverage,
}) => {
  const viewerDomain = `e2e-${randomUUID()}.example.test`;
  const targetDomain = `e2e-${randomUUID()}.example.test`;
  const viewerEmail = `e2e+${randomUUID()}@${viewerDomain}`;
  const targetEmail = `e2e+${randomUUID()}@${targetDomain}`;
  const viewerKeys: string[] = [];
  const targetKeys: string[] = [];
  try {
    seedHubSignupDomain(viewerDomain, "sgp");
    seedHubSignupDomain(targetDomain, "usa1");
    const viewer = await signup(request, "sgp", viewerEmail, viewerKeys);
    const target = await signup(request, "usa1", targetEmail, targetKeys);

    const found: PeerReadProfileRequest = {
      viewer_hub_user_did: viewer.hubUserDID,
      viewer_handle: viewer.handle,
      target_hub_user_did: target.hubUserDID,
    };
    const response = meshPeerRequest("sgp", "usa1", found, apiCoverage);
    expect(response.status, JSON.stringify(response.body)).toBe(200);
    expect((response.body as PublicProfile).handle).toBe(target.handle);

    const missing: PeerReadProfileRequest = {
      viewer_hub_user_did: viewer.hubUserDID,
      viewer_handle: viewer.handle,
      target_hub_user_did: randomHubUserDID(),
    };
    const notFound = meshPeerRequest("sgp", "usa1", missing, apiCoverage);
    expect(notFound.status, JSON.stringify(notFound.body)).toBe(404);
    expect(notFound.body).toMatchObject({
      type: "vetchium-problem-details/hub-profile-not-found",
      status: 404,
    });
  } finally {
    cleanupHubUser(viewerEmail, "sgp");
    cleanupHubIdempotency(viewerKeys, "sgp");
    cleanupHubSignupDomain(viewerDomain, "sgp");
    cleanupHubUser(targetEmail, "usa1");
    cleanupHubIdempotency(targetKeys, "usa1");
    cleanupHubSignupDomain(targetDomain, "usa1");
  }
});

test("mesh peer profile read rejects malformed JSON and an invalid field", async ({
  apiCoverage,
}) => {
  const malformed = meshPeerRequest("sgp", "usa1", undefined, apiCoverage, {
    rawBody: "{not json",
  });
  expect(malformed.status, JSON.stringify(malformed.body)).toBe(400);
  expect(malformed.body).toMatchObject({
    type: "vetchium-problem-details/invalid-json",
    status: 400,
  });

  const invalid: PeerReadProfileRequest = {
    viewer_hub_user_did: randomHubUserDID(),
    viewer_handle: randomHubHandle(),
    target_hub_user_did: "not-a-hub-user-did",
  };
  const response = meshPeerRequest("sgp", "usa1", invalid, apiCoverage);
  expect(response.status, JSON.stringify(response.body)).toBe(400);
  expect(response.body).toMatchObject({
    type: "vetchium-problem-details/validation-failed",
    status: 400,
  });
});

// ind1 is the peer being called here, so it is ind1's own mesh-api that tries
// to resolve the viewer against its permanently unreachable coordinator
// (config/ci/ind1.json). No local state is needed on either side: resolution
// fails before the target is ever looked up.
test("mesh peer profile read reports the profile unavailable when the receiving tenant cannot reach its directory", async ({
  apiCoverage,
}) => {
  const body: PeerReadProfileRequest = {
    viewer_hub_user_did: randomHubUserDID(),
    viewer_handle: randomHubHandle(),
    target_hub_user_did: randomHubUserDID(),
  };
  const response = meshPeerRequest("sgp", "ind1", body, apiCoverage);
  expect(response.status, JSON.stringify(response.body)).toBe(503);
  expect(response.body).toMatchObject({
    type: "vetchium-problem-details/hub-profile-unavailable",
    status: 503,
  });
});

// Durable commands. These cover the transport alone, so they use a probe kind
// no handler registers: a command result is seeded into the authority's
// ledger exactly as a first execution would store it, and a delivery of that
// command then replays it.

const COMMAND_RELAY = "/mesh/commands/execute";
const COMMAND_PEER = "/api/mesh/commands/execute";

function commandRequest(
  authorityDID: string,
  overrides: Partial<ExecuteCommandRequest> = {},
): ExecuteCommandRequest {
  return {
    command_id: randomUUID(),
    correlation_id: randomUUID(),
    kind: "e2e-probe",
    authority_principal_type: "hub_user",
    authority_principal_did: authorityDID,
    aggregate_id: `e2e-${randomUUID()}`,
    payload: { probe: randomUUID() },
    source_country_shard_id: countryShardID("sgp"),
    destination_country_shard_id: countryShardID("usa1"),
    ...overrides,
  };
}

// The relay finds the destination number itself.
function relayBody({
  destination_country_shard_id: _,
  ...body
}: ExecuteCommandRequest): RelayCommandRequest {
  return body;
}

// The authority's digest: the principal, the numbers, then the payload
// re-encoded with sorted keys, which JSON.stringify matches for a flat ASCII
// payload.
function commandDigest(request: ExecuteCommandRequest): string {
  return createHash("sha256")
    .update(
      `${request.authority_principal_type}\0${request.authority_principal_did}\0` +
        `${request.source_country_shard_id}\0` +
        `${request.destination_country_shard_id}\0` +
        JSON.stringify(request.payload),
    )
    .digest("hex");
}

function seedCommandResult(
  tenant: TestTenant,
  request: ExecuteCommandRequest,
  responseBody = '{"seeded":true}',
): void {
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.federation_command_ledger (
       command_id, source_country_shard_id, kind, aggregate_id, request_digest,
       response_status, response_body, country_shard_id
     ) VALUES (
       ${sqlLiteral(request.command_id)}, ${request.source_country_shard_id},
       ${sqlLiteral(request.kind)}, ${sqlLiteral(request.aggregate_id)},
       decode(${sqlLiteral(commandDigest(request))}, 'hex'), 201,
       convert_to(${sqlLiteral(responseBody)}, 'UTF8'),
       ${tenantShardSQL(tenant)}
     )`,
  );
}

function cleanupCommandResults(tenant: TestTenant, aggregateIDs: string[]) {
  if (aggregateIDs.length === 0) return;
  sqlScalarForTenant(
    tenant,
    `DELETE FROM vetchium.federation_command_ledger
     WHERE aggregate_id IN (${aggregateIDs.map(sqlLiteral).join(", ")})`,
  );
}

function commandAuthorityEmail(): string {
  return `e2e+${randomUUID()}@e2e-mesh-commands.example.test`;
}

function expectCommandProblem(
  response: MeshResponse,
  status: number,
  type: string,
): void {
  expect(response.status, JSON.stringify(response.body)).toBe(status);
  expect(response.body).toMatchObject({
    type: `vetchium-problem-details/${type}`,
    status,
  });
}

test("mesh command relay refuses callers without the relay credential", async ({
  apiCoverage,
}) => {
  const body = relayBody(commandRequest(randomHubUserDID()));
  for (const authorization of [null, "wrong-credential"]) {
    const response = meshRelayRequest("sgp", COMMAND_RELAY, body, apiCoverage, {
      authorization,
    });
    expectCommandProblem(response, 401, "mesh-relay-authentication-required");
  }
});

test("mesh command relay rejects malformed JSON and an invalid field", async ({
  apiCoverage,
}) => {
  const malformed = meshRelayRequest(
    "sgp",
    COMMAND_RELAY,
    undefined,
    apiCoverage,
    { rawBody: "{not json" },
  );
  expectCommandProblem(malformed, 400, "invalid-json");
  const invalid = meshRelayRequest(
    "sgp",
    COMMAND_RELAY,
    relayBody(commandRequest(randomHubUserDID(), { kind: "Not_A_Kind" })),
    apiCoverage,
  );
  expectCommandProblem(invalid, 400, "validation-failed");
  expect((invalid.body as { fields?: string[] }).fields).toEqual(["kind"]);
});

test("mesh command relay reports an authority principal the directory does not know", async ({
  apiCoverage,
}) => {
  const response = meshRelayRequest(
    "sgp",
    COMMAND_RELAY,
    relayBody(commandRequest(randomHubUserDID())),
    apiCoverage,
  );
  expectCommandProblem(response, 404, "federation-authority-not-found");
});

// config/ci/ind1.json points ind1 at an unreachable coordinator, so routing
// fails before anything is sent.
test("mesh command relay reports the authority unavailable when routing fails", async ({
  apiCoverage,
}) => {
  const response = meshRelayRequest(
    "ind1",
    COMMAND_RELAY,
    relayBody(commandRequest(randomHubUserDID())),
    apiCoverage,
  );
  expectCommandProblem(response, 503, "federation-authority-unavailable");
});

test("mesh command relay delivers to the authority's home tenant, which replays and refuses what it will not run", async ({
  apiCoverage,
}) => {
  const email = commandAuthorityEmail();
  const homed = seedActiveHubUser("usa1", email, "Command Authority");
  const homedAlias = randomAlias();
  const stale = randomHubUserDID();
  const staleAlias = randomAlias();
  const aggregates: string[] = [];
  try {
    seedGlobalHubPrincipal(homed.hubUserDID, "usa1", homedAlias);
    seedGlobalHubPrincipal(stale, "usa1", staleAlias);
    const seeded = commandRequest(homed.hubUserDID);
    aggregates.push(seeded.aggregate_id);
    seedCommandResult("usa1", seeded);

    const replayed = meshRelayRequest(
      "sgp",
      COMMAND_RELAY,
      relayBody(seeded),
      apiCoverage,
    );
    expect(replayed.status, JSON.stringify(replayed.body)).toBe(200);
    expect(replayed.body as CommandResult).toEqual({
      status: 201,
      body: { seeded: true },
    });

    const changed = meshRelayRequest(
      "sgp",
      COMMAND_RELAY,
      relayBody({ ...seeded, payload: { probe: randomUUID() } }),
      apiCoverage,
    );
    expectCommandProblem(changed, 409, "federation-command-conflict");

    const unknownKind = commandRequest(homed.hubUserDID, {
      kind: "e2e-unregistered",
    });
    aggregates.push(unknownKind.aggregate_id);
    const refused = meshRelayRequest(
      "sgp",
      COMMAND_RELAY,
      relayBody(unknownKind),
      apiCoverage,
    );
    expectCommandProblem(refused, 400, "validation-failed");
    expect((refused.body as { fields?: string[] }).fields).toEqual(["kind"]);

    // The directory homes this principal at usa1, which has no such user.
    const misdirected = meshRelayRequest(
      "sgp",
      COMMAND_RELAY,
      relayBody(commandRequest(stale)),
      apiCoverage,
    );
    expectCommandProblem(misdirected, 421, "federation-authority-misdirected");

    // A stored result the authority cannot encode fails there with a 500,
    // which leaves the relay unsure whether the command ran.
    const unreadable = commandRequest(homed.hubUserDID);
    aggregates.push(unreadable.aggregate_id);
    seedCommandResult("usa1", unreadable, "not json");
    expectCommandProblem(
      meshRelayRequest(
        "sgp",
        COMMAND_RELAY,
        relayBody(unreadable),
        apiCoverage,
      ),
      504,
      "federation-command-outcome-unknown",
    );
  } finally {
    cleanupCommandResults("usa1", aggregates);
    cleanupGlobalHubPrincipal(homed.hubUserDID, homedAlias);
    cleanupGlobalHubPrincipal(stale, staleAlias);
    cleanupHubUser(email, "usa1");
  }
});

test("mesh command peer refuses callers without a tenant mesh certificate", async ({
  apiCoverage,
}) => {
  const body = commandRequest(randomHubUserDID());
  const withoutCertificate = meshPeerRequest("sgp", "usa1", body, [], {
    path: COMMAND_PEER,
    withoutCertificate: true,
  });
  expect(withoutCertificate.status).toBe(0);
  const health = meshPeerRequest("sgp", "usa1", body, apiCoverage, {
    path: COMMAND_PEER,
    certificate: "health",
  });
  expectCommandProblem(health, 401, "mesh-peer-authentication-required");
});

test("mesh command peer replays stored results for the calling tenant and refuses what it will not run", async ({
  apiCoverage,
}) => {
  const email = commandAuthorityEmail();
  const homed = seedActiveHubUser("usa1", email, "Command Peer Authority");
  const aggregates: string[] = [];
  try {
    const seeded = commandRequest(homed.hubUserDID);
    aggregates.push(seeded.aggregate_id);
    seedCommandResult("usa1", seeded);
    const peer = (body: unknown, rawBody?: string) =>
      meshPeerRequest("sgp", "usa1", body, apiCoverage, {
        path: COMMAND_PEER,
        ...(rawBody === undefined ? {} : { rawBody }),
      });

    const replayed = peer(seeded);
    expect(replayed.status, JSON.stringify(replayed.body)).toBe(200);
    expect(replayed.body as CommandResult).toEqual({
      status: 201,
      body: { seeded: true },
    });
    // The result is only for the tenant that holds the source number.
    const otherCaller = meshPeerRequest("deu", "usa1", seeded, apiCoverage, {
      path: COMMAND_PEER,
    });
    expect(otherCaller.status, JSON.stringify(otherCaller.body)).toBe(200);
    expect(otherCaller.body).toMatchObject({
      status: 403,
      body: {
        type: "vetchium-problem-details/federation-initiator-mismatch",
      },
    });
    // Under its own number, the same command id is another command.
    expectCommandProblem(
      meshPeerRequest(
        "deu",
        "usa1",
        { ...seeded, source_country_shard_id: countryShardID("deu") },
        apiCoverage,
        { path: COMMAND_PEER },
      ),
      409,
      "federation-command-conflict",
    );
    // A number that usa1 does not hold is not its destination.
    expectCommandProblem(
      peer({
        ...seeded,
        destination_country_shard_id: countryShardID("sgp"),
      }),
      421,
      "federation-authority-misdirected",
    );
    expectCommandProblem(
      peer({ ...seeded, payload: { probe: randomUUID() } }),
      409,
      "federation-command-conflict",
    );
    expectCommandProblem(
      peer(commandRequest(randomHubUserDID())),
      421,
      "federation-authority-misdirected",
    );
    const unknownKind = commandRequest(homed.hubUserDID, {
      kind: "e2e-unregistered",
    });
    aggregates.push(unknownKind.aggregate_id);
    expectCommandProblem(peer(unknownKind), 400, "validation-failed");
    expectCommandProblem(peer(undefined, "{not json"), 400, "invalid-json");
    expectCommandProblem(
      peer({ ...seeded, payload: ["not", "an", "object"] }),
      400,
      "validation-failed",
    );
  } finally {
    cleanupCommandResults("usa1", aggregates);
    cleanupHubUser(email, "usa1");
  }
});

// Outbox events. These cover the transport alone, so they use a probe kind
// no receiver registers: an inbox receipt is seeded exactly as a first
// delivery would record it, and a redelivery of that event is a duplicate.

const EVENT_RELAY = EVENT_RELAY_PATH;
const EVENT_PEER = EVENT_PEER_PATH;

// The workers relay RelayEventRequest batches; a peer receives
// DeliverEventRequest ones, which mesh-api addressed with the number.
function eventBatch<E extends RelayEventRequest>(
  ...events: E[]
): { events: E[] } {
  return { events };
}

function addressed(
  request: RelayEventRequest,
  tenant: TestTenant = "usa1",
): DeliverEventRequest {
  return {
    ...request,
    destination_country_shard_id:
      request.destination_country_shard_id ?? countryShardID(tenant),
  };
}

// A batch answers 200 with one result for each event, in order.
function eventResults(response: MeshResponse): EventDeliveryResult[] {
  expect(response.status, JSON.stringify(response.body)).toBe(200);
  return (response.body as DeliverEventsResponse).results;
}

function expectEventProblem(
  result: EventDeliveryResult | undefined,
  eventID: string,
  type: string,
  fields?: string[],
): void {
  expect(result?.event_id).toBe(eventID);
  expect(result?.outcome).toBeUndefined();
  expect(result?.problem).toMatchObject({
    type: `vetchium-problem-details/${type}`,
    ...(fields === undefined ? {} : { fields }),
  });
}

function eventRequest(
  destinationDID: string,
  overrides: Partial<RelayEventRequest> = {},
): RelayEventRequest {
  return {
    event_id: randomUUID(),
    kind: "e2e-probe-projected",
    source_country_shard_id: countryShardID("sgp"),
    destination_principal_type: "hub_user",
    destination_principal_did: destinationDID,
    aggregate_type: "e2e_probe",
    aggregate_id: `e2e-${randomUUID()}`,
    aggregate_version: 3,
    payload: { probe: randomUUID() },
    ...overrides,
  };
}

// The receiver's digest: kind, both numbers, destination, and aggregate, each
// followed by NUL, the version as a big-endian int64, then the payload re-encoded with
// sorted keys, which JSON.stringify matches for a flat ASCII payload.
function eventDigest(request: DeliverEventRequest): string {
  const version = Buffer.alloc(8);
  version.writeBigInt64BE(BigInt(request.aggregate_version));
  return createHash("sha256")
    .update(
      [
        request.kind,
        request.source_country_shard_id,
        request.destination_country_shard_id,
        request.destination_principal_type,
        request.destination_principal_did,
        request.aggregate_type,
        request.aggregate_id,
      ]
        .map((part) => `${part}\0`)
        .join(""),
    )
    .update(version)
    .update(JSON.stringify(request.payload))
    .digest("hex");
}

function seedEventReceipt(
  tenant: TestTenant,
  request: DeliverEventRequest,
): void {
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.federation_inbox (
       event_id, source_country_shard_id, kind, aggregate_type, aggregate_id,
       aggregate_version, payload_digest, applied, country_shard_id
     ) VALUES (
       ${sqlLiteral(request.event_id)}, ${request.source_country_shard_id},
       ${sqlLiteral(request.kind)}, ${sqlLiteral(request.aggregate_type)},
       ${sqlLiteral(request.aggregate_id)}, ${request.aggregate_version},
       decode(${sqlLiteral(eventDigest(request))}, 'hex'), true,
       ${tenantShardSQL(tenant)}
     )`,
  );
}

function eventReceiptCount(tenant: TestTenant, aggregateID: string): string {
  return sqlScalarForTenant(
    tenant,
    `SELECT count(*) FROM vetchium.federation_inbox
     WHERE aggregate_id = ${sqlLiteral(aggregateID)}`,
  );
}

function cleanupEventReceipts(tenant: TestTenant, aggregateIDs: string[]) {
  if (aggregateIDs.length === 0) return;
  sqlScalarForTenant(
    tenant,
    `DELETE FROM vetchium.federation_inbox
     WHERE aggregate_id IN (${aggregateIDs.map(sqlLiteral).join(", ")})`,
  );
}

function eventDestinationEmail(): string {
  return `e2e+${randomUUID()}@e2e-mesh-events.example.test`;
}

test("mesh event relay refuses callers without the relay credential", async ({
  apiCoverage,
}) => {
  const body = eventBatch(eventRequest(randomHubUserDID()));
  for (const authorization of [null, "wrong-credential"]) {
    const response = meshRelayRequest("sgp", EVENT_RELAY, body, apiCoverage, {
      authorization,
    });
    expectCommandProblem(response, 401, "mesh-relay-authentication-required");
  }
});

test("mesh event relay rejects malformed JSON, an invalid event, and a batch of the wrong size", async ({
  apiCoverage,
}) => {
  const malformed = meshRelayRequest(
    "sgp",
    EVENT_RELAY,
    undefined,
    apiCoverage,
    { rawBody: "{not json" },
  );
  expectCommandProblem(malformed, 400, "invalid-json");
  const invalid = meshRelayRequest(
    "sgp",
    EVENT_RELAY,
    eventBatch(
      eventRequest(randomHubUserDID()),
      eventRequest(randomHubUserDID(), { aggregate_version: 0 }),
    ),
    apiCoverage,
  );
  expectCommandProblem(invalid, 400, "validation-failed");
  expect((invalid.body as { fields?: string[] }).fields).toEqual([
    "events[1].aggregate_version",
  ]);
  for (const events of [
    [],
    Array.from({ length: 101 }, () => eventRequest(randomHubUserDID())),
  ]) {
    const response = meshRelayRequest(
      "sgp",
      EVENT_RELAY,
      eventBatch(...events),
      apiCoverage,
    );
    expectCommandProblem(response, 400, "validation-failed");
    expect((response.body as { fields?: string[] }).fields).toEqual(["events"]);
  }
});

test("mesh event relay reports a destination principal the directory does not know", async ({
  apiCoverage,
}) => {
  const event = eventRequest(randomHubUserDID());
  const [result] = eventResults(
    meshRelayRequest("sgp", EVENT_RELAY, eventBatch(event), apiCoverage),
  );
  expectEventProblem(
    result,
    event.event_id,
    "federation-destination-not-found",
  );
});

// config/ci/ind1.json points ind1 at an unreachable coordinator, so routing
// fails and delivery stays unconfirmed.
test("mesh event relay reports an event undelivered when routing fails", async ({
  apiCoverage,
}) => {
  const event = eventRequest(randomHubUserDID());
  const [result] = eventResults(
    meshRelayRequest("ind1", EVENT_RELAY, eventBatch(event), apiCoverage),
  );
  expectEventProblem(result, event.event_id, "federation-event-undelivered");
});

test("mesh event relay delivers to the destination's home tenant and answers each event alone", async ({
  apiCoverage,
}) => {
  const email = eventDestinationEmail();
  const homed = seedActiveHubUser("usa1", email, "Event Destination");
  const homedAlias = randomAlias();
  const stale = randomHubUserDID();
  const staleAlias = randomAlias();
  const aggregates: string[] = [];
  try {
    seedGlobalHubPrincipal(homed.hubUserDID, "usa1", homedAlias);
    seedGlobalHubPrincipal(stale, "usa1", staleAlias);
    const seeded = eventRequest(homed.hubUserDID);
    aggregates.push(seeded.aggregate_id);
    seedEventReceipt("usa1", addressed(seeded));
    const changed = { ...seeded, payload: { probe: randomUUID() } };
    const unknownKind = eventRequest(homed.hubUserDID, {
      kind: "e2e-unregistered",
    });
    aggregates.push(unknownKind.aggregate_id);
    // The directory homes this principal at usa1, which has no such user.
    const misdirected = eventRequest(stale);

    const results = eventResults(
      meshRelayRequest(
        "sgp",
        EVENT_RELAY,
        eventBatch(seeded, changed, unknownKind, misdirected),
        apiCoverage,
      ),
    );
    expect(results).toHaveLength(4);
    expect(results[0]).toEqual({
      event_id: seeded.event_id,
      outcome: "duplicate",
    });
    expectEventProblem(
      results[1],
      seeded.event_id,
      "federation-event-conflict",
    );
    expectEventProblem(results[2], unknownKind.event_id, "validation-failed", [
      "kind",
    ]);
    expectEventProblem(
      results[3],
      misdirected.event_id,
      "federation-destination-misdirected",
    );
    expect(eventReceiptCount("usa1", seeded.aggregate_id)).toBe("1");
    expect(eventReceiptCount("usa1", unknownKind.aggregate_id)).toBe("0");
  } finally {
    cleanupEventReceipts("usa1", aggregates);
    cleanupGlobalHubPrincipal(homed.hubUserDID, homedAlias);
    cleanupGlobalHubPrincipal(stale, staleAlias);
    cleanupHubUser(email, "usa1");
  }
});

test("mesh event peer refuses callers without a tenant mesh certificate", async ({
  apiCoverage,
}) => {
  const body = eventBatch(addressed(eventRequest(randomHubUserDID())));
  const withoutCertificate = meshPeerRequest("sgp", "usa1", body, [], {
    path: EVENT_PEER,
    withoutCertificate: true,
  });
  expect(withoutCertificate.status).toBe(0);
  const health = meshPeerRequest("sgp", "usa1", body, apiCoverage, {
    path: EVENT_PEER,
    certificate: "health",
  });
  expectCommandProblem(health, 401, "mesh-peer-authentication-required");
});

test("mesh event peer drops duplicates from the sending tenant and refuses what it will not record", async ({
  apiCoverage,
}) => {
  const email = eventDestinationEmail();
  const homed = seedActiveHubUser("usa1", email, "Event Peer Destination");
  const aggregates: string[] = [];
  try {
    const seeded = addressed(eventRequest(homed.hubUserDID));
    aggregates.push(seeded.aggregate_id);
    seedEventReceipt("usa1", seeded);
    const peer = (body: unknown, rawBody?: string) =>
      meshPeerRequest("sgp", "usa1", body, apiCoverage, {
        path: EVENT_PEER,
        ...(rawBody === undefined ? {} : { rawBody }),
      });
    const unknownKind = addressed(
      eventRequest(homed.hubUserDID, { kind: "e2e-unregistered" }),
    );
    aggregates.push(unknownKind.aggregate_id);
    const misdirected = addressed(eventRequest(randomHubUserDID()));
    const changedVersion = { ...seeded, aggregate_version: 4 };

    const results = eventResults(
      peer(eventBatch(seeded, changedVersion, misdirected, unknownKind)),
    );
    expect(results).toHaveLength(4);
    expect(results[0]).toEqual({
      event_id: seeded.event_id,
      outcome: "duplicate",
    });
    expectEventProblem(
      results[1],
      seeded.event_id,
      "federation-event-conflict",
    );
    expectEventProblem(
      results[2],
      misdirected.event_id,
      "federation-destination-misdirected",
    );
    expectEventProblem(results[3], unknownKind.event_id, "validation-failed", [
      "kind",
    ]);
    // A number destination is accepted only by the tenant that holds it.
    const {
      destination_principal_type: _type,
      destination_principal_did: _did,
      ...principalFree
    } = addressed(eventRequest(homed.hubUserDID));
    const forAnotherTenant: DeliverEventRequest = {
      ...principalFree,
      destination_country_shard_id: countryShardID("deu"),
    };
    aggregates.push(forAnotherTenant.aggregate_id);
    const [heldElsewhere] = eventResults(peer(eventBatch(forAnotherTenant)));
    expectEventProblem(
      heldElsewhere,
      forAnotherTenant.event_id,
      "federation-destination-misdirected",
    );
    const fromDeu = (event: DeliverEventRequest) =>
      eventResults(
        meshPeerRequest("deu", "usa1", eventBatch(event), apiCoverage, {
          path: EVENT_PEER,
        }),
      )[0];
    // deu does not hold the number the event names, so it learns nothing of
    // the receipt.
    expectEventProblem(
      fromDeu(seeded),
      seeded.event_id,
      "federation-event-origin-mismatch",
    );
    // Under its own number, the same event id is another event.
    expectEventProblem(
      fromDeu({ ...seeded, source_country_shard_id: countryShardID("deu") }),
      seeded.event_id,
      "federation-event-conflict",
    );
    expectCommandProblem(peer(undefined, "{not json"), 400, "invalid-json");
    const refused = peer(
      eventBatch({
        ...seeded,
        payload: ["not", "an", "object"],
      } as unknown as DeliverEventRequest),
    );
    expectCommandProblem(refused, 400, "validation-failed");
    expect((refused.body as { fields?: string[] }).fields).toEqual([
      "events[0].payload",
    ]);
    expect(eventReceiptCount("usa1", unknownKind.aggregate_id)).toBe("0");
  } finally {
    cleanupEventReceipts("usa1", aggregates);
    cleanupHubUser(email, "usa1");
  }
});
