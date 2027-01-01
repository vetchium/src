import { randomUUID } from "node:crypto";
import type {
  PeerSearchUsersRequest,
  PeerSearchUsersResponse,
  RelaySearchUsersRequest,
  SearchedUser,
} from "typespec/hub/follows/search";
import type { OperationStatus } from "typespec/hub/operations/operations";
import { InvalidPaginationKeyError } from "typespec/problem/common";
import {
  InvalidJSONError,
  ValidationFailedError,
} from "typespec/problem/details";
import { AuthenticationRequiredError } from "typespec/problem/hub/authentication";
import { HubUserSearchUnavailableError } from "typespec/problem/hub/follows";
import {
  ProfileNotFoundError,
  ProfileUnavailableError,
} from "typespec/problem/hub/profile";
import type { TestTenant } from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import {
  expectFollowing,
  expectSearch,
  followSettled,
  HubFollowsAPI,
} from "../lib/hub-follows.ts";
import { Cast, expectProblem, type PostUser } from "../lib/hub-posts.ts";
import { meshPeerRequest, meshRelayRequest } from "../lib/mesh.ts";

/** A lower-case word no other test's user carries, so a search finds only
 * this test's users. */
function token(): string {
  return `zq${randomUUID().replaceAll("-", "").slice(0, 12)}`;
}

function apis(
  request: ConstructorParameters<typeof Cast>[0],
  tenant: TestTenant,
) {
  const hub = new HubAPI(request, tenant);
  return {
    hub,
    follows: new HubFollowsAPI(hub),
    blocks: new HubBlocksAPI(hub),
  };
}

async function search(
  api: ReturnType<typeof apis>,
  who: PostUser,
  region: string,
  query: string,
  limit?: number,
) {
  return expectSearch(
    await api.follows.searchUsers(
      { region, query, ...(limit === undefined ? {} : { limit }) },
      who.token,
    ),
  );
}

function handles(users: SearchedUser[]): string[] {
  return users.map((user) => user.handle);
}

const none = {
  follow: "none",
  blocked: false,
  muted: false,
  blocked_by_them: false,
};

/** Gives a Silver user an alias and waits for the claim to settle. */
async function claimAlias(
  api: ReturnType<typeof apis>,
  user: PostUser,
  alias: string,
): Promise<void> {
  const key = hubIdempotencyKey();
  user.keys.push(key);
  const claim = await api.hub.setAlias(
    { profile_alias: alias },
    { token: user.token, idempotencyKey: key },
  );
  expect(claim.status(), await claim.text()).toBe(202);
  const operationID = ((await claim.json()) as { operation_id: string })
    .operation_id;
  await expect
    .poll(
      async () => {
        const status = await api.hub.operationStatus(
          { operation_id: operationID },
          user.token,
        );
        return ((await status.json()) as OperationStatus).state;
      },
      { timeout: 15_000 },
    )
    .toBe("succeeded");
}

test("search in the viewer's region matches a name, a handle, and an alias, ignoring case, prefix matches first, without the viewer or a DID", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const word = token();
    const api = apis(request, "sgp");
    const viewer = await cast.user("sgp", `${word} Viewer`);
    const byPrefix = await cast.user("sgp", `${word} Alpha`);
    const byContains = await cast.user("sgp", `Beta ${word} Gamma`);
    const byAlias = await cast.silver("sgp", "Aaron Aliased");
    await claimAlias(api, byAlias, `${word}-al`);

    const found = await search(api, viewer, "sgp", word.toUpperCase());
    // Prefix matches first (the alias, then the name that starts with the
    // word, by display name), then the name that only contains it.
    expect(handles(found.users)).toEqual([
      byAlias.handle,
      byPrefix.handle,
      byContains.handle,
    ]);
    expect(found.next_pagination_key).toBeUndefined();
    expect(found.users[0]).toMatchObject({
      handle: byAlias.handle,
      alias: `${word}-al`,
      display_name: "Aaron Aliased",
      relationship: none,
    });
    expect(found.users[1]).toMatchObject({
      display_name: `${word} Alpha`,
      relationship: none,
    });
    expect(found.users[1]?.alias).toBeUndefined();

    // A handle substring finds one user; the viewer's own handle finds none.
    // Only the end is random: two users of this test share the start.
    const byHandle = await search(
      api,
      viewer,
      "sgp",
      byContains.handle.slice(-10),
    );
    expect(handles(byHandle.users)).toEqual([byContains.handle]);
    expect(
      handles(
        (await search(api, viewer, "sgp", viewer.handle.slice(-10))).users,
      ),
    ).toEqual([]);

    // The viewer is never a result, and no DID reaches the browser.
    const text = JSON.stringify(found);
    expect(handles(found.users)).not.toContain(viewer.handle);
    for (const user of cast.users) expect(text).not.toContain(user.did);
    expect(text).not.toContain("hub_user_did");

    // A query that matches nobody answers an empty list.
    expect((await search(api, viewer, "sgp", `${word}-nobody`)).users).toEqual(
      [],
    );
  } finally {
    cast.cleanup();
  }
});

test("search in another region answers its users with the viewer's relationship", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const word = token();
    const api = apis(request, "sgp");
    const viewer = await cast.user("sgp", `Viewer ${word}`);
    const remote = await cast.user("usa1", `${word} Remote`);
    // The same word in the viewer's own region does not leak into usa1.
    await cast.user("sgp", `${word} Local`);

    const found = await search(api, viewer, "usa1", word);
    expect(handles(found.users)).toEqual([remote.handle]);
    expect(found.users[0]).toMatchObject({
      display_name: `${word} Remote`,
      relationship: none,
    });
    expect(JSON.stringify(found)).not.toContain(remote.did);

    // A follow from the result shows on the next search.
    await followSettled(
      api.follows,
      viewer.token,
      remote.handle,
      cast.key(viewer),
    );
    await expect
      .poll(
        async () =>
          (await search(api, viewer, "usa1", word)).users[0]?.relationship
            .follow,
        { timeout: 30_000, intervals: [500] },
      )
      .toBe("following");
  } finally {
    cast.cleanup();
  }
});

for (const region of ["sgp", "usa1"] as const) {
  test(`search reads follow, block, mute, and blocked-by-them from the viewer's tenant (${region})`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const word = token();
      const api = apis(request, "sgp");
      const other = apis(request, region);
      const viewer = await cast.user("sgp", `Viewer ${word}`);
      const target = await cast.user(region, `${word} Target`);
      const state = async () =>
        (await search(api, viewer, region, word)).users[0]?.relationship;

      await followSettled(
        api.follows,
        viewer.token,
        target.handle,
        cast.key(viewer),
      );
      await expect.poll(state, { timeout: 30_000, intervals: [500] }).toEqual({
        ...none,
        follow: "following",
      });

      const unfollowed = await api.follows.unfollow(
        { user: target.handle },
        viewer.token,
      );
      expect(unfollowed.status(), await unfollowed.text()).toBe(204);
      await expectFollowing(api.follows, viewer.token, target.handle, "none");
      expect(await state()).toEqual(none);

      const muted = await api.blocks.mute(
        { user: target.handle },
        viewer.token,
      );
      expect(muted.status(), await muted.text()).toBe(204);
      expect(await state()).toEqual({ ...none, muted: true });
      const unmuted = await api.blocks.unmute(
        { user: target.handle },
        viewer.token,
      );
      expect(unmuted.status(), await unmuted.text()).toBe(204);

      const blocked = await api.blocks.block(
        { user: target.handle },
        viewer.token,
      );
      expect(blocked.status(), await blocked.text()).toBe(204);
      expect(await state()).toEqual({ ...none, blocked: true });
      const unblocked = await api.blocks.unblock(
        { user: target.handle },
        viewer.token,
      );
      expect(unblocked.status(), await unblocked.text()).toBe(204);
      expect(await state()).toEqual(none);

      // The other user blocks the viewer; the viewer's tenant learns of it
      // by event.
      const blockedBy = await other.blocks.block(
        { user: viewer.handle },
        target.token,
      );
      expect(blockedBy.status(), await blockedBy.text()).toBe(204);
      await expect.poll(state, { timeout: 30_000, intervals: [500] }).toEqual({
        ...none,
        blocked_by_them: true,
      });
    } finally {
      cast.cleanup();
    }
  });
}

test("search pages with a limit in order, without repeats, and ends without a key", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const word = token();
    const api = apis(request, "sgp");
    const viewer = await cast.user("sgp", `Viewer ${word}`);
    const expected: string[] = [];
    for (const letter of ["A", "B", "C", "D"]) {
      expected.push((await cast.user("sgp", `${word} ${letter}`)).handle);
    }
    // Two users share one display name; the handle breaks the tie.
    const twins = [
      await cast.user("sgp", `${word} E`),
      await cast.user("sgp", `${word} E`),
    ].sort((a, b) => a.handle.localeCompare(b.handle));
    expected.push(...twins.map((user) => user.handle));
    // A contains-only match comes after every prefix match.
    expected.push((await cast.user("sgp", `A ${word}`)).handle);

    const seen: string[] = [];
    let key: string | undefined;
    let pages = 0;
    do {
      const response = await expectSearch(
        await api.follows.searchUsers(
          {
            region: "sgp",
            query: word,
            limit: 2,
            ...(key === undefined ? {} : { pagination_key: key }),
          },
          viewer.token,
        ),
      );
      expect(response.users.length).toBeLessThanOrEqual(2);
      seen.push(...handles(response.users));
      key = response.next_pagination_key;
      pages += 1;
      expect(pages).toBeLessThan(10);
    } while (key !== undefined);
    expect(seen).toEqual(expected);
    expect(new Set(seen).size).toBe(seen.length);
    expect(pages).toBe(4);

    // A page that ends exactly at the last match carries no key.
    const all = await search(api, viewer, "sgp", word, 7);
    expect(all.users).toHaveLength(7);
    expect(all.next_pagination_key).toBeUndefined();
  } finally {
    cast.cleanup();
  }
});

test("search refuses a bad query, region, limit, and key, bad JSON, and a missing session", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const word = token();
    const api = apis(request, "sgp");
    const viewer = await cast.user("sgp", `${word} Viewer`);
    for (const user of ["A", "B"]) await cast.user("sgp", `${word} ${user}`);
    const send = (body: unknown) =>
      api.follows.searchUsersRaw(body, viewer.token);
    const refused = async (body: unknown, field: string) => {
      const response = await send(body);
      await expectProblem(response, 400, ValidationFailedError.type);
      expect((await response.json()).fields, JSON.stringify(body)).toEqual([
        field,
      ]);
    };

    // Query: 1 and 65 code points, whitespace, and U+0000.
    for (const query of [
      "a",
      "é",
      "😀",
      "x".repeat(65),
      "é".repeat(65),
      "   ",
      " a ",
      "a\u0000b",
      "",
    ]) {
      await refused({ region: "sgp", query }, "query");
    }
    await refused({ region: "sgp" }, "query");
    // 2 and 64 code points, multi-byte letters, and padding are accepted.
    for (const query of [
      "éé",
      "😀😀",
      "x".repeat(64),
      "é".repeat(64),
      `  ${word}  `,
    ]) {
      expect((await send({ region: "sgp", query })).status(), query).toBe(200);
    }

    // Region: missing, malformed, and outside the catalog.
    await refused({ query: word }, "region");
    for (const region of ["", "SGP", "bad region", "sgp/../x"]) {
      await refused({ region, query: word }, "region");
    }
    for (const region of ["mars", "unknown1"]) {
      await refused({ region, query: word }, "region");
    }

    // Limit.
    for (const limit of [0, 51, -1]) {
      await refused({ region: "sgp", query: word, limit }, "limit");
    }
    for (const limit of [1, 50]) {
      expect((await send({ region: "sgp", query: word, limit })).status()).toBe(
        200,
      );
    }
    await refused(
      { region: "sgp", query: word, pagination_key: "" },
      "pagination_key",
    );

    // Several fields at once.
    const several = await send({ region: "", query: "a", limit: 0 });
    await expectProblem(several, 400, ValidationFailedError.type);
    expect((await several.json()).fields).toEqual(["region", "query", "limit"]);

    // A key that was altered, or that came from another search.
    const first = await search(api, viewer, "sgp", word, 1);
    const key = first.next_pagination_key;
    expect(key).toBeDefined();
    const altered = `A${key?.slice(1)}`;
    for (const bad of [
      "not-a-key",
      altered === key ? `B${key?.slice(1)}` : altered,
      `${key}x`,
      key?.split(".")[0] ?? "",
    ]) {
      await expectProblem(
        await send({
          region: "sgp",
          query: word,
          limit: 1,
          pagination_key: bad,
        }),
        400,
        InvalidPaginationKeyError.type,
      );
    }
    await expectProblem(
      await send({
        region: "sgp",
        query: `${word} A`,
        limit: 1,
        pagination_key: key,
      }),
      400,
      InvalidPaginationKeyError.type,
    );
    await expectProblem(
      await send({
        region: "usa1",
        query: word,
        limit: 1,
        pagination_key: key,
      }),
      400,
      InvalidPaginationKeyError.type,
    );
    // Another user cannot use the key.
    const stranger = await cast.user("sgp", "Stranger");
    await expectProblem(
      await api.follows.searchUsersRaw(
        { region: "sgp", query: word, limit: 1, pagination_key: key },
        stranger.token,
      ),
      400,
      InvalidPaginationKeyError.type,
    );

    // Malformed JSON, an unknown field, and values of the wrong type.
    for (const body of [
      { region: "sgp", query: 7 },
      { region: 7, query: word },
      { region: "sgp", query: word, limit: 1.5 },
      { region: "sgp", query: word, limit: "5" },
    ]) {
      await expectProblem(await send(body), 400, InvalidJSONError.type);
    }
    await expectProblem(
      await api.follows.rawJSON("/users/search", "{", viewer.token),
      400,
      InvalidJSONError.type,
    );
    await expectProblem(
      await send({ region: "sgp", query: word, extra: true }),
      400,
      InvalidJSONError.type,
    );

    // No session and a token that is not one.
    await expectProblem(
      await api.follows.searchUsersRaw({ region: "sgp", query: word }),
      401,
      AuthenticationRequiredError.type,
    );
    await expectProblem(
      await api.follows.searchUsersRaw(
        { region: "sgp", query: word },
        "not-a-session",
      ),
      401,
      AuthenticationRequiredError.type,
    );
  } finally {
    cast.cleanup();
  }
});

// ind1's coordinator link is deliberately broken in CI (config/ci/ind1.json),
// so sgp cannot get an answer from ind1.
test("search of a region that does not answer is 503 hub-user-search-unavailable", async ({
  request,
  apiCoverage,
}) => {
  const cast = new Cast(request);
  try {
    const api = apis(request, "sgp");
    const viewer = await cast.user("sgp", `${token()} Viewer`);
    const response = await api.follows.searchUsers(
      { region: "ind1", query: token() },
      viewer.token,
    );
    await expectProblem(response, 503, HubUserSearchUnavailableError.type);
    expect(await response.json()).toMatchObject({
      title: HubUserSearchUnavailableError.title,
      status: 503,
      detail: HubUserSearchUnavailableError.detail,
    });

    // The relay itself answers the same problem for the silent tenant.
    const relayBody: RelaySearchUsersRequest = {
      tenant: "ind1",
      search: {
        viewer_hub_user_did: viewer.did,
        viewer_handle: viewer.handle,
        query: token(),
        limit: 20,
      },
    };
    const relay = meshRelayRequest(
      "sgp",
      "/mesh/users/search",
      relayBody,
      apiCoverage,
    );
    expect(relay.status, JSON.stringify(relay.body)).toBe(503);
    expect(relay.body).toMatchObject({
      type: HubUserSearchUnavailableError.type,
    });
  } finally {
    cast.cleanup();
  }
});

test("mesh user search serves a verified viewer and refuses an unverified one", async ({
  request,
  apiCoverage,
}) => {
  const cast = new Cast(request);
  try {
    const word = token();
    const viewer = await cast.user("usa1", `${word} Viewer`);
    const remote = await cast.user("sgp", `${word} Remote`);
    const local = await cast.user("usa1", `${word} Local`);
    const search: PeerSearchUsersRequest = {
      viewer_hub_user_did: viewer.did,
      viewer_handle: viewer.handle,
      query: word,
      limit: 20,
    };

    const peer = meshPeerRequest("usa1", "sgp", search, apiCoverage, {
      path: "/api/mesh/users/search",
    });
    expect(peer.status, JSON.stringify(peer.body)).toBe(200);
    const peerBody = peer.body as PeerSearchUsersResponse;
    expect(peerBody.users.map((user) => user.handle)).toEqual([remote.handle]);
    expect(peerBody.has_more).toBe(false);

    // The relay of the viewer's own tenant reads the other tenant's users
    // through its peer listener, and its own users from its database.
    for (const [tenant, expected] of [
      ["sgp", remote.handle],
      ["usa1", local.handle],
    ] as const) {
      const relayBody: RelaySearchUsersRequest = { tenant, search };
      const relay = meshRelayRequest(
        "usa1",
        "/mesh/users/search",
        relayBody,
        apiCoverage,
      );
      expect(relay.status, JSON.stringify(relay.body)).toBe(200);
      expect(
        (relay.body as PeerSearchUsersResponse).users.map(
          (user) => user.handle,
        ),
      ).toEqual([expected]);
    }

    // deu does not home the viewer, so sgp refuses and reveals no name.
    const stranger = meshPeerRequest("deu", "sgp", search, apiCoverage, {
      path: "/api/mesh/users/search",
    });
    expect(stranger.status, JSON.stringify(stranger.body)).toBe(404);
    expect(stranger.body).toMatchObject({ type: ProfileNotFoundError.type });
    expect(JSON.stringify(stranger.body)).not.toContain(remote.handle);
    expect(JSON.stringify(stranger.body)).not.toContain("Remote");

    // The serving tenant admits a peer's viewer by the DID alone, and no
    // search uses the handle (PST-RD-003). The viewer's own relay compares it
    // and refuses a handle that does not match the DID.
    const mismatch = { ...search, viewer_handle: remote.handle };
    const peerMismatch = meshPeerRequest("usa1", "sgp", mismatch, apiCoverage, {
      path: "/api/mesh/users/search",
    });
    expect(peerMismatch.status, JSON.stringify(peerMismatch.body)).toBe(200);
    expect(peerMismatch.body).toEqual(peer.body);
    const relayMismatch = meshRelayRequest(
      "usa1",
      "/mesh/users/search",
      { tenant: "sgp", search: mismatch },
      apiCoverage,
    );
    expect(relayMismatch.status, JSON.stringify(relayMismatch.body)).toBe(404);
    expect(relayMismatch.body).toMatchObject({
      type: ProfileNotFoundError.type,
    });
    expect(JSON.stringify(relayMismatch.body)).not.toContain("Remote");
  } finally {
    cast.cleanup();
  }
});

test("mesh user search rejects malformed JSON, invalid fields, and a missing or wrong relay credential", async ({
  request,
  apiCoverage,
}) => {
  const cast = new Cast(request);
  try {
    const viewer = await cast.user("usa1");
    const valid: PeerSearchUsersRequest = {
      viewer_hub_user_did: viewer.did,
      viewer_handle: viewer.handle,
      query: token(),
      limit: 20,
    };
    const relayPath = "/mesh/users/search";
    const peerPath = "/api/mesh/users/search";

    const relayMalformed = meshRelayRequest(
      "usa1",
      relayPath,
      undefined,
      apiCoverage,
      { rawBody: "{not json" },
    );
    expect(relayMalformed.status).toBe(400);
    expect(relayMalformed.body).toMatchObject({ type: InvalidJSONError.type });
    const peerMalformed = meshPeerRequest(
      "usa1",
      "sgp",
      undefined,
      apiCoverage,
      { path: peerPath, rawBody: "{not json" },
    );
    expect(peerMalformed.status).toBe(400);
    expect(peerMalformed.body).toMatchObject({ type: InvalidJSONError.type });

    const invalids: PeerSearchUsersRequest[] = [
      { ...valid, query: "a" },
      { ...valid, query: "x".repeat(65) },
      { ...valid, limit: 0 },
      { ...valid, limit: 51 },
      { ...valid, viewer_handle: "Not A Handle" },
      { ...valid, viewer_hub_user_did: "not-a-did" },
      {
        ...valid,
        after: { prefix_rank: 2, sort_name: "a", handle: viewer.handle },
      },
      {
        ...valid,
        after: { prefix_rank: 0, sort_name: "", handle: viewer.handle },
      },
    ];
    for (const invalid of invalids) {
      const label = JSON.stringify(invalid);
      const relayInvalid = meshRelayRequest(
        "usa1",
        relayPath,
        { tenant: "usa1", search: invalid },
        apiCoverage,
      );
      expect(relayInvalid.status, label).toBe(400);
      expect(relayInvalid.body, label).toMatchObject({
        type: ValidationFailedError.type,
      });
      const peerInvalid = meshPeerRequest("usa1", "sgp", invalid, apiCoverage, {
        path: peerPath,
      });
      expect(peerInvalid.status, label).toBe(400);
      expect(peerInvalid.body, label).toMatchObject({
        type: ValidationFailedError.type,
      });
    }
    const badTenant = meshRelayRequest(
      "usa1",
      relayPath,
      { tenant: "Not A Tenant", search: valid },
      apiCoverage,
    );
    expect(badTenant.status).toBe(400);
    expect(badTenant.body).toMatchObject({ type: ValidationFailedError.type });

    const body: RelaySearchUsersRequest = { tenant: "usa1", search: valid };
    for (const authorization of [null, "Bearer wrong-credential"]) {
      const refused = meshRelayRequest("usa1", relayPath, body, apiCoverage, {
        authorization,
      });
      expect(refused.status, String(authorization)).toBe(401);
      expect(refused.body).toMatchObject({
        type: "vetchium-problem-details/mesh-relay-authentication-required",
      });
    }

    // The handshake fails before any HTTP status exists without a
    // certificate; a certificate that names no tenant homes no viewer.
    expect(
      meshPeerRequest("usa1", "sgp", valid, [], {
        path: peerPath,
        withoutCertificate: true,
      }).status,
    ).toBe(0);
    const health = meshPeerRequest("usa1", "sgp", valid, apiCoverage, {
      path: peerPath,
      certificate: "health",
    });
    expect(health.status, JSON.stringify(health.body)).toBe(404);
    expect(health.body).toMatchObject({ type: ProfileNotFoundError.type });
  } finally {
    cast.cleanup();
  }
});

test("mesh user search of a tenant that cannot verify the viewer is 503", async ({
  apiCoverage,
}) => {
  const body: PeerSearchUsersRequest = {
    viewer_hub_user_did: `018f7e32-7b5a-7d31-8fd0-${randomUUID().replaceAll("-", "").slice(0, 12)}`,
    viewer_handle: `${randomUUID().replaceAll("-", "").slice(0, 8)}-0123456789a`,
    query: token(),
    limit: 20,
  };
  const peer = meshPeerRequest("sgp", "ind1", body, apiCoverage, {
    path: "/api/mesh/users/search",
  });
  expect(peer.status, JSON.stringify(peer.body)).toBe(503);
  expect(peer.body).toMatchObject({ type: ProfileUnavailableError.type });
});
