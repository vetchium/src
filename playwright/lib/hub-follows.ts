import type { APIResponse } from "@playwright/test";
import type { RelationshipState } from "typespec/hub/blocks/blocks";
import type {
  FollowUserRequest,
  ListFollowingRequest,
  ListFollowingResponse,
} from "typespec/hub/follows/follows";
import type {
  SearchUsersRequest,
  SearchUsersResponse,
} from "typespec/hub/follows/search";
import { expect } from "./admin-fixtures.ts";
import type { HubAPI } from "./hub-api.ts";

export type FollowOperation =
  | "/follows/follow"
  | "/follows/unfollow"
  | "/follows/list"
  | "/relationships/state"
  | "/users/search";

/** Typed clients for the follow operations and the relationship state.
 * Malformed input goes through `raw` and `rawJSON`. */
export class HubFollowsAPI {
  constructor(readonly hub: HubAPI) {}

  follow(
    body: FollowUserRequest,
    token: string,
    idempotencyKey: string,
  ): Promise<APIResponse> {
    return this.hub.post("/follows/follow", body, { token, idempotencyKey });
  }

  unfollow(body: FollowUserRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/follows/unfollow", body, { token });
  }

  list(body: ListFollowingRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/follows/list", body, { token });
  }

  state(body: FollowUserRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/relationships/state", body, { token });
  }

  searchUsers(body: SearchUsersRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/users/search", body, { token });
  }

  /** A search body of any shape, for validation cases. */
  searchUsersRaw(body: unknown, token?: string): Promise<APIResponse> {
    return this.hub.post("/users/search", body, token ? { token } : {});
  }

  /** A body of any shape, for validation cases. */
  raw(
    operation: FollowOperation,
    body: unknown,
    token?: string,
    idempotencyKey?: string,
  ): Promise<APIResponse> {
    return this.hub.post(operation, body, {
      ...(token ? { token } : {}),
      ...(idempotencyKey ? { idempotencyKey } : {}),
    });
  }

  /** A body that is not JSON. */
  rawJSON(
    operation: FollowOperation,
    body: string,
    token?: string,
    idempotencyKey?: string,
  ): Promise<APIResponse> {
    return this.hub.postRaw(operation, body, {
      ...(token ? { token } : {}),
      ...(idempotencyKey ? { idempotencyKey } : {}),
    });
  }
}

export async function expectState(
  response: APIResponse,
): Promise<RelationshipState> {
  expect(response.status(), await response.text()).toBe(200);
  expect(response.headers()["cache-control"]).toBe("no-store");
  return (await response.json()) as RelationshipState;
}

export async function expectFollowList(
  response: APIResponse,
): Promise<ListFollowingResponse> {
  expect(response.status(), await response.text()).toBe(200);
  expect(response.headers()["cache-control"]).toBe("no-store");
  return (await response.json()) as ListFollowingResponse;
}

/**
 * Waits until the caller's relationship with `user` reads `want`. A follow
 * to another region, an unfollow, and a block reach the other tenant by event
 * or command, so the other side's view may lag by a moment.
 */
export async function expectFollowing(
  api: HubFollowsAPI,
  token: string,
  user: string,
  want: RelationshipState["follow"] = "following",
): Promise<void> {
  await expect
    .poll(
      async () => (await expectState(await api.state({ user }, token))).follow,
      {
        timeout: 30_000,
        intervals: [250],
      },
    )
    .toBe(want);
}

/**
 * Follows and waits for `204`. A follow to another region answers `202` until
 * the followed user's tenant answers, so the same key repeats until it settles.
 */
export async function followSettled(
  api: HubFollowsAPI,
  token: string,
  user: string,
  idempotencyKey: string,
): Promise<void> {
  const response = await api.follow({ user }, token, idempotencyKey);
  if (response.status() === 202) {
    await expect
      .poll(
        async () =>
          (await api.follow({ user }, token, idempotencyKey)).status(),
        { timeout: 30_000, intervals: [500] },
      )
      .toBe(204);
    return;
  }
  expect(response.status(), await response.text()).toBe(204);
}

export async function expectSearch(
  response: APIResponse,
): Promise<SearchUsersResponse> {
  expect(response.status(), await response.text()).toBe(200);
  expect(response.headers()["cache-control"]).toBe("no-store");
  return (await response.json()) as SearchUsersResponse;
}
