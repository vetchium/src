import { randomUUID } from "node:crypto";
import type { PublicProfile } from "typespec/hub/profile/public";
import {
  IdempotencyKeyConflictError,
  InvalidPaginationKeyError,
} from "typespec/problem/common";
import {
  InvalidJSONError,
  ValidationFailedError,
} from "typespec/problem/details";
import { AuthenticationRequiredError } from "typespec/problem/hub/authentication";
import {
  HubFollowBlockedByYouError,
  HubFollowLimitReachedError,
  HubFollowRefusedError,
  HubFollowUnavailableError,
} from "typespec/problem/hub/follows";
import { HubPostReplyRefusedError } from "typespec/problem/hub/posts";
import {
  ProfileNotFoundError,
  ProfileUnavailableError,
} from "typespec/problem/hub/profile";
import {
  cleanupGlobalHubPrincipal,
  deleteHubRelationshipCopy,
  hubAuditEventsForActor,
  insertHubFollowingCopies,
  insertHubFollowLog,
  seedGlobalHubPrincipal,
  type TestTenant,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI } from "../lib/hub-api.ts";
import { setHubHome } from "../lib/hub-applicant.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import {
  expectFollowing,
  expectFollowList,
  expectState,
  HubFollowsAPI,
} from "../lib/hub-follows.ts";
import {
  Cast,
  expectNoContent,
  expectPost,
  expectProblem,
  expectReplies,
  expectReply,
  HubPostsAPI,
  HubRepliesAPI,
  type PostUser,
} from "../lib/hub-posts.ts";

interface Scenario {
  name: string;
  followee: TestTenant;
  follower: TestTenant;
}

const sameRegion: Scenario = {
  name: "same region",
  followee: "sgp",
  follower: "sgp",
};

const scenarios: Scenario[] = [
  sameRegion,
  { name: "cross region", followee: "sgp", follower: "usa1" },
];

function randomHubUserDID(): string {
  return `018f7e32-7b5a-7d31-8fd0-${randomUUID().replaceAll("-", "").slice(0, 12)}`;
}

function unknownHandle(): string {
  return `${randomUUID().replaceAll("-", "").slice(0, 8)}-0123456789a`;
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
    posts: new HubPostsAPI(hub),
    replies: new HubRepliesAPI(hub),
  };
}

type Apis = ReturnType<typeof apis>;

/** A Silver followee `a` and a follower `b`, in the regions of a scenario. */
interface World {
  a: PostUser;
  b: PostUser;
  at: Apis;
  from: Apis;
}

async function world(
  cast: Cast,
  request: ConstructorParameters<typeof Cast>[0],
  scenario: Scenario,
): Promise<World> {
  return {
    a: await cast.silver(scenario.followee, "Followed User"),
    b: await cast.user(scenario.follower, "Following User"),
    at: apis(request, scenario.followee),
    from: apis(request, scenario.follower),
  };
}

/** Follows and expects `204`; a `202` is driven to `204` by the same key. */
async function follow(
  cast: Cast,
  api: Apis,
  who: PostUser,
  whom: PostUser,
  key = cast.key(who),
): Promise<void> {
  const response = await api.follows.follow(
    { user: whom.handle },
    who.token,
    key,
  );
  if (response.status() === 202) {
    await expect
      .poll(
        async () =>
          (
            await api.follows.follow({ user: whom.handle }, who.token, key)
          ).status(),
        { timeout: 30_000, intervals: [500] },
      )
      .toBe(204);
    return;
  }
  expect(response.status(), await response.text()).toBe(204);
}

async function stateOf(api: Apis, who: PostUser, whom: PostUser) {
  return expectState(await api.follows.state({ user: whom.handle }, who.token));
}

async function rangeOf(
  api: Apis,
  viewer: PostUser,
  profile: PostUser,
): Promise<string> {
  const response = await api.hub.readProfile(
    { address: profile.handle },
    viewer.token,
  );
  expect(response.status(), await response.text()).toBe(200);
  return ((await response.json()) as PublicProfile).follower_range;
}

/** The count worker applies follower counts, so a range follows a follow or
 * an unfollow after the worker's interval (PST-FOL-010). */
async function awaitRange(w: World, range: string): Promise<void> {
  await expect
    .poll(() => rangeOf(w.from, w.b, w.a), {
      timeout: 30_000,
      intervals: [250],
    })
    .toBe(range);
}

for (const scenario of scenarios) {
  test(`follow (${scenario.name}) reads following, repeats as a no-op, replays one key, lists the user, shows a range, and audits`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      expect(await stateOf(w.from, w.b, w.a)).toEqual({
        follow: "none",
        blocked: false,
        muted: false,
        blocked_by_them: false,
      });
      expect(await rangeOf(w.from, w.b, w.a)).toBe("none");

      const key = cast.key(w.b);
      await follow(cast, w.from, w.b, w.a, key);
      await expectFollowing(w.from.follows, w.b.token, w.a.handle);
      expect(await stateOf(w.from, w.b, w.a)).toEqual({
        follow: "following",
        blocked: false,
        muted: false,
        blocked_by_them: false,
      });
      // A repeat with a new key, and a replay of the first key, change nothing.
      await follow(cast, w.from, w.b, w.a);
      await follow(cast, w.from, w.b, w.a, key);

      const listed = await expectFollowList(
        await w.from.follows.list({}, w.b.token),
      );
      expect(listed.following_count).toBe(1);
      expect(listed.users).toHaveLength(1);
      expect(listed.users[0]).toMatchObject({
        handle: w.a.handle,
        state: "following",
      });
      expect(Date.parse(listed.users[0]?.followed_at ?? "")).toBeGreaterThan(0);
      expect(listed.next_pagination_key).toBeUndefined();

      // Only the follower reads the list; the followed user has none.
      const mirror = await expectFollowList(
        await w.at.follows.list({}, w.a.token),
      );
      expect(mirror).toMatchObject({ users: [], following_count: 0 });

      // The follower count is public only as a range, never a number.
      await awaitRange(w, "1-9");
      const read = await w.from.hub.readProfile(
        { address: w.a.handle },
        w.b.token,
      );
      expect(JSON.stringify(await read.json())).not.toContain("follower_count");

      expect(
        hubAuditEventsForActor(w.b.did, "hub.follow.requested", w.b.tenant),
      ).toHaveLength(1);
      expect(
        hubAuditEventsForActor(w.b.did, "hub.follow.settled", w.b.tenant),
      ).toHaveLength(1);
      await expect
        .poll(
          () =>
            hubAuditEventsForActor(w.b.did, "hub.follow.accepted", w.a.tenant)
              .length,
        )
        .toBe(1);
      for (const event of hubAuditEventsForActor(
        w.b.did,
        "hub.follow.requested",
        w.b.tenant,
      )) {
        expect(event.entity_id).toBe(w.a.did);
        expect(JSON.stringify(event)).not.toContain("words");
      }

      // Unfollow ends the follow on both sides and drops the range.
      await expectNoContent(
        await w.from.follows.unfollow({ user: w.a.handle }, w.b.token),
      );
      await expectNoContent(
        await w.from.follows.unfollow({ user: w.a.handle }, w.b.token),
      );
      expect((await stateOf(w.from, w.b, w.a)).follow).toBe("none");
      expect(
        (await expectFollowList(await w.from.follows.list({}, w.b.token)))
          .following_count,
      ).toBe(0);
      await awaitRange(w, "none");
      expect(
        hubAuditEventsForActor(w.b.did, "hub.follow.ended", w.b.tenant),
      ).toHaveLength(1);
    } finally {
      cast.cleanup();
    }
  });

  test(`block (${scenario.name}) refuses the follower, ends follows both ways, and unblock restores none`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      await follow(cast, w.from, w.b, w.a);
      await follow(cast, w.at, w.a, w.b);
      await awaitRange(w, "1-9");

      await expectNoContent(
        await w.at.blocks.block({ user: w.b.handle }, w.a.token),
      );
      // The blocker's own follow and the blocked user's follow both ended.
      expect(await stateOf(w.at, w.a, w.b)).toEqual({
        follow: "none",
        blocked: true,
        muted: false,
        blocked_by_them: false,
      });
      await expect
        .poll(async () => await stateOf(w.from, w.b, w.a))
        .toEqual({
          follow: "none",
          blocked: false,
          muted: false,
          blocked_by_them: true,
        });
      for (const [api, who] of [
        [w.at, w.a],
        [w.from, w.b],
      ] as const) {
        expect(
          (await expectFollowList(await api.follows.list({}, who.token)))
            .following_count,
        ).toBe(0);
      }
      await awaitRange(w, "none");
      await expect
        .poll(() => rangeOf(w.at, w.a, w.b), { timeout: 30_000 })
        .toBe("none");

      // The blocked user cannot follow; the blocker cannot follow either.
      await expectProblem(
        await w.from.follows.follow(
          { user: w.a.handle },
          w.b.token,
          cast.key(w.b),
        ),
        403,
        HubFollowRefusedError.type,
      );
      expect((await stateOf(w.from, w.b, w.a)).follow).toBe("none");
      await expectProblem(
        await w.at.follows.follow(
          { user: w.b.handle },
          w.a.token,
          cast.key(w.a),
        ),
        409,
        HubFollowBlockedByYouError.type,
      );
      expect((await stateOf(w.at, w.a, w.b)).follow).toBe("none");

      // Unblock restores no follow, and the other user may follow again.
      await expectNoContent(
        await w.at.blocks.unblock({ user: w.b.handle }, w.a.token),
      );
      await expect
        .poll(async () => (await stateOf(w.from, w.b, w.a)).blocked_by_them)
        .toBe(false);
      expect((await stateOf(w.from, w.b, w.a)).follow).toBe("none");
      expect((await stateOf(w.at, w.a, w.b)).follow).toBe("none");
      expect(
        (await expectFollowList(await w.from.follows.list({}, w.b.token)))
          .following_count,
      ).toBe(0);
      await follow(cast, w.from, w.b, w.a);
      await expectFollowing(w.from.follows, w.b.token, w.a.handle);
    } finally {
      cast.cleanup();
    }
  });

  test(`mute (${scenario.name}) ends the follow, and a follow of a muted user unmutes`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      await follow(cast, w.from, w.b, w.a);
      await expectFollowing(w.from.follows, w.b.token, w.a.handle);
      await awaitRange(w, "1-9");

      await expectNoContent(
        await w.from.blocks.mute({ user: w.a.handle }, w.b.token),
      );
      expect(await stateOf(w.from, w.b, w.a)).toEqual({
        follow: "none",
        blocked: false,
        muted: true,
        blocked_by_them: false,
      });
      await awaitRange(w, "none");

      await follow(cast, w.from, w.b, w.a);
      await expectFollowing(w.from.follows, w.b.token, w.a.handle);
      expect(await stateOf(w.from, w.b, w.a)).toMatchObject({
        follow: "following",
        muted: false,
      });
      expect(
        hubAuditEventsForActor(w.b.did, "hub.mute.deleted", w.b.tenant),
      ).toHaveLength(1);
    } finally {
      cast.cleanup();
    }
  });

  test(`a block freezes the blocked user's replies and marks posts and replies (${scenario.name})`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      // A third user, `c`, replies on the post too, in the follower's region.
      const c = await cast.user(scenario.follower, "Third User");
      const post = await expectPost(
        await w.at.posts.create({ body: "The post" }, w.a),
        201,
      );
      const say = async (
        who: PostUser,
        api: Apis,
        body: string,
        parent?: string,
      ) =>
        expectReply(
          await api.replies.reply(
            {
              owner: w.a.handle,
              post_id: post.post_id,
              body,
              ...(parent === undefined ? {} : { parent_reply_id: parent }),
            },
            who.token,
            cast.key(who),
          ),
          200,
        );
      const top = await say(w.b, w.from, "Top reply");
      const cReply = await say(c, w.from, "Reply of c");
      const sub = await say(w.b, w.from, "Sub-reply", cReply.reply_id);
      expect(top.blocked_by_author).toBe(false);

      // Nothing is blocked yet.
      const before = await w.from.posts.get(
        { owner: w.a.handle, post_id: post.post_id },
        w.b.token,
      );
      expect((await expectPost(before, 200)).blocked_by_owner).toBe(false);

      // The post owner blocks b: b's edits above and on the post freeze.
      await expectNoContent(
        await w.at.blocks.block({ user: w.b.handle }, w.a.token),
      );
      await expect
        .poll(async () => (await stateOf(w.from, w.b, w.a)).blocked_by_them)
        .toBe(true);
      await expectProblem(
        await w.from.replies.edit(
          { reply_id: top.reply_id, body: "Edited", revision: 1 },
          w.b.token,
        ),
        403,
        HubPostReplyRefusedError.type,
      );
      const marked = await expectPost(
        await w.from.posts.get(
          { owner: w.a.handle, post_id: post.post_id },
          w.b.token,
        ),
        200,
      );
      expect(marked.blocked_by_owner).toBe(true);
      const listed = await w.from.posts.list({ owner: w.a.handle }, w.b.token);
      expect(
        (
          (await listed.json()) as { posts: { blocked_by_owner: boolean }[] }
        ).posts.map((entry) => entry.blocked_by_owner),
      ).toEqual([true]);
      // The blocked user still reads the thread and may remove the reply.
      const thread = await expectReplies(
        await w.from.replies.list(
          { owner: w.a.handle, post_id: post.post_id },
          w.b.token,
        ),
      );
      expect(thread.replies.map((reply) => reply.reply_id)).toEqual([
        top.reply_id,
        cReply.reply_id,
      ]);
      await expectNoContent(
        await w.from.replies.remove({ reply_id: top.reply_id }, w.b.token),
      );

      // The author of a reply blocks b: b cannot edit the reply below it, and
      // its reply carries blocked_by_author for b.
      await expectNoContent(
        await w.from.blocks.block({ user: w.b.handle }, c.token),
      );
      await expect
        .poll(async () => (await stateOf(w.from, w.b, c)).blocked_by_them)
        .toBe(true);
      await expectProblem(
        await w.from.replies.edit(
          { reply_id: sub.reply_id, body: "Edited sub", revision: 1 },
          w.b.token,
        ),
        403,
        HubPostReplyRefusedError.type,
      );
      const after = await expectReplies(
        await w.from.replies.list(
          { owner: w.a.handle, post_id: post.post_id },
          w.b.token,
        ),
      );
      const byC = after.replies.find(
        (reply) => reply.reply_id === cReply.reply_id,
      );
      expect(byC?.blocked_by_author).toBe(true);
      // The post owner's own view marks nothing.
      const own = await expectReplies(
        await w.at.replies.list(
          { owner: w.a.handle, post_id: post.post_id },
          w.a.token,
        ),
      );
      expect(own.replies.every((reply) => !reply.blocked_by_author)).toBe(true);
    } finally {
      cast.cleanup();
    }
  });
}

test("follow answers 202 while the followed user's region does not home them, then completes with the same key", async ({
  request,
}) => {
  const cast = new Cast(request);
  let followee: PostUser | undefined;
  try {
    const w = await world(cast, request, scenarios[1]!);
    followee = w.a;
    const key = cast.key(w.b);
    setHubHome(w.a.did, "deu");
    try {
      const pending = await w.from.follows.follow(
        { user: w.a.handle },
        w.b.token,
        key,
      );
      expect(pending.status(), await pending.text()).toBe(202);
      expect(pending.headers()["cache-control"]).toBe("no-store");
      expect(
        ((await pending.json()) as { operation_id: string }).operation_id,
      ).toBeTruthy();
      // The follower's tenant reports the follow as pending.
      expect((await stateOf(w.from, w.b, w.a)).follow).toBe("pending");
      const listed = await expectFollowList(
        await w.from.follows.list({}, w.b.token),
      );
      expect(listed.users[0]).toMatchObject({
        handle: w.a.handle,
        state: "pending",
      });
      expect(listed.following_count).toBe(1);
    } finally {
      setHubHome(w.a.did, w.a.tenant);
    }
    await follow(cast, w.from, w.b, w.a, key);
    await expectFollowing(w.from.follows, w.b.token, w.a.handle);
    await awaitRange(w, "1-9");
  } finally {
    if (followee !== undefined) setHubHome(followee.did, followee.tenant);
    cast.cleanup();
  }
});

test("follow answers 503 hub-follow-unavailable when no region answers and leaves nothing pending", async ({
  request,
}) => {
  const cast = new Cast(request);
  let followee: PostUser | undefined;
  try {
    const w = await world(cast, request, scenarios[1]!);
    followee = w.a;
    setHubHome(w.a.did, "gone");
    try {
      await expectProblem(
        await w.from.follows.follow(
          { user: w.a.handle },
          w.b.token,
          cast.key(w.b),
        ),
        503,
        HubFollowUnavailableError.type,
      );
    } finally {
      setHubHome(w.a.did, w.a.tenant);
    }
    expect((await stateOf(w.from, w.b, w.a)).follow).toBe("none");
    expect(
      (await expectFollowList(await w.from.follows.list({}, w.b.token)))
        .following_count,
    ).toBe(0);
  } finally {
    if (followee !== undefined) setHubHome(followee.did, followee.tenant);
    cast.cleanup();
  }
});

test("follow refuses a follower who blocked the user and leaves the state unchanged", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const w = await world(cast, request, scenarios[0]!);
    await expectNoContent(
      await w.from.blocks.block({ user: w.a.handle }, w.b.token),
    );
    await expectProblem(
      await w.from.follows.follow(
        { user: w.a.handle },
        w.b.token,
        cast.key(w.b),
      ),
      409,
      HubFollowBlockedByYouError.type,
    );
    expect(await stateOf(w.from, w.b, w.a)).toMatchObject({
      follow: "none",
      blocked: true,
    });
    await awaitRange(w, "none");
  } finally {
    cast.cleanup();
  }
});

test("follow answers 429 hub-follow-limit-reached at 200 follows a day and at 5,000 follows, and changes nothing", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const w = await world(cast, request, scenarios[0]!);
    const other = await cast.user("sgp", "Another User");
    insertHubFollowLog(w.b.did, w.b.tenant, 200);
    const daily = await w.from.follows.follow(
      { user: w.a.handle },
      w.b.token,
      cast.key(w.b),
    );
    await expectProblem(daily, 429, HubFollowLimitReachedError.type);
    expect((await daily.json()).limit).toBe("daily");
    expect((await stateOf(w.from, w.b, w.a)).follow).toBe("none");

    insertHubFollowingCopies(other.did, other.tenant, 5000);
    const capped = await w.from.follows.follow(
      { user: w.a.handle },
      other.token,
      cast.key(other),
    );
    await expectProblem(capped, 429, HubFollowLimitReachedError.type);
    expect((await capped.json()).limit).toBe("following");
    expect((await stateOf(w.from, other, w.a)).follow).toBe("none");
    await awaitRange(w, "none");
  } finally {
    cast.cleanup();
  }
});

test("follow, unfollow, list, and state refuse bad input, a missing session, and a replayed key for another user", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const w = await world(cast, request, scenarios[0]!);
    const api = w.from.follows;
    const key = cast.key(w.b);

    for (const user of [w.b.handle, "!", ""]) {
      for (const [operation, send] of [
        ["follow", () => api.follow({ user }, w.b.token, cast.key(w.b))],
        ["unfollow", () => api.unfollow({ user }, w.b.token)],
        ["state", () => api.state({ user }, w.b.token)],
      ] as const) {
        const response = await send();
        await expectProblem(response, 400, ValidationFailedError.type);
        expect((await response.json()).fields, operation).toEqual(["user"]);
      }
    }
    for (const send of [
      () => api.follow({ user: unknownHandle() }, w.b.token, cast.key(w.b)),
      () => api.unfollow({ user: unknownHandle() }, w.b.token),
      () => api.state({ user: unknownHandle() }, w.b.token),
    ]) {
      await expectProblem(await send(), 404, ProfileNotFoundError.type);
    }

    // A missing or short Idempotency-Key.
    for (const header of [undefined, "short"]) {
      const response = await api.raw(
        "/follows/follow",
        { user: w.a.handle },
        w.b.token,
        header,
      );
      await expectProblem(response, 400, ValidationFailedError.type);
      expect((await response.json()).fields).toEqual(["Idempotency-Key"]);
    }

    // Malformed JSON.
    for (const operation of [
      "/follows/follow",
      "/follows/unfollow",
      "/follows/list",
      "/relationships/state",
    ] as const) {
      await expectProblem(
        await api.rawJSON(operation, "{", w.b.token, cast.key(w.b)),
        400,
        InvalidJSONError.type,
      );
    }

    // No session.
    for (const operation of [
      "/follows/follow",
      "/follows/unfollow",
      "/follows/list",
      "/relationships/state",
    ] as const) {
      await expectProblem(
        await api.raw(
          operation,
          { user: w.a.handle },
          undefined,
          cast.key(w.b),
        ),
        401,
        AuthenticationRequiredError.type,
      );
    }

    // The list bounds its limit and its key.
    for (const limit of [0, 51]) {
      const response = await api.list({ limit }, w.b.token);
      await expectProblem(response, 400, ValidationFailedError.type);
      expect((await response.json()).fields).toEqual(["limit"]);
    }
    await expectProblem(
      await api.list({ pagination_key: "not-a-key" }, w.b.token),
      400,
      InvalidPaginationKeyError.type,
    );

    // A key replays for the same request and conflicts for another user.
    await follow(cast, w.from, w.b, w.a, key);
    const other = await cast.user("sgp", "Another User");
    await expectProblem(
      await api.follow({ user: other.handle }, w.b.token, key),
      409,
      IdempotencyKeyConflictError.type,
    );
    expect((await stateOf(w.from, w.b, other)).follow).toBe("none");

    // An unfollow of a user never followed is a no-op.
    await expectNoContent(
      await api.unfollow({ user: other.handle }, w.b.token),
    );
  } finally {
    cast.cleanup();
  }
});

test("the follow list pages newest first by signed keys and the key binds to its list", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const w = await world(cast, request, scenarios[0]!);
    const second = await cast.user("sgp", "Second Followed");
    const third = await cast.user("sgp", "Third Followed");
    for (const followed of [w.a, second, third]) {
      await follow(cast, w.from, w.b, followed);
    }
    const first = await expectFollowList(
      await w.from.follows.list({ limit: 2 }, w.b.token),
    );
    expect(first.following_count).toBe(3);
    expect(first.users.map((user) => user.handle)).toEqual([
      third.handle,
      second.handle,
    ]);
    expect(first.next_pagination_key).toBeTruthy();
    const rest = await expectFollowList(
      await w.from.follows.list(
        { limit: 2, pagination_key: first.next_pagination_key! },
        w.b.token,
      ),
    );
    expect(rest.users.map((user) => user.handle)).toEqual([w.a.handle]);
    expect(rest.next_pagination_key).toBeUndefined();
    // Another user cannot use the key.
    await expectProblem(
      await w.from.follows.list(
        { pagination_key: first.next_pagination_key! },
        second.token,
      ),
      400,
      InvalidPaginationKeyError.type,
    );
  } finally {
    cast.cleanup();
  }
});

// The alias names a user homed in ind1, whose directory link is deliberately
// broken in CI (config/ci/ind1.json). The global directory resolves the alias,
// but the profile relay cannot read the permanent handle from ind1.
test("follow, unfollow, state, block, and mute answer 503 hub-profile-unavailable when the address is an alias of a user in an unreachable region", async ({
  request,
}) => {
  const cast = new Cast(request);
  const did = randomHubUserDID();
  const alias = `e2e-${randomUUID().replaceAll("-", "").slice(0, 20)}`;
  try {
    const w = await world(cast, request, sameRegion);
    seedGlobalHubPrincipal(did, "ind1", alias);
    const user = alias;
    const token = w.b.token;
    for (const send of [
      () => w.from.follows.follow({ user }, token, cast.key(w.b)),
      () => w.from.follows.unfollow({ user }, token),
      () => w.from.follows.state({ user }, token),
      () => w.from.blocks.block({ user }, token),
      () => w.from.blocks.unblock({ user }, token),
      () => w.from.blocks.mute({ user }, token),
      () => w.from.blocks.unmute({ user }, token),
    ]) {
      await expectProblem(await send(), 503, ProfileUnavailableError.type);
    }
    // Nothing was stored.
    expect(
      (await expectFollowList(await w.from.follows.list({}, token)))
        .following_count,
    ).toBe(0);
  } finally {
    cleanupGlobalHubPrincipal(did, alias);
    cast.cleanup();
  }
});

test("follow succeeds after the follower's copy was reaped following an unfollow, by retrying with the sequence the followed user's tenant holds (PST-FOL-006)", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const w = await world(cast, request, sameRegion);
    await follow(cast, w.from, w.b, w.a);
    await expectFollowing(w.from.follows, w.b.token, w.a.handle);
    await expectNoContent(
      await w.from.follows.unfollow({ user: w.a.handle }, w.b.token),
    );
    // The followed user's tenant has applied the unfollow once the follower
    // count is gone, so its follower_seq is ahead of a reaped copy's.
    await awaitRange(w, "none");
    deleteHubRelationshipCopy(w.b.tenant, w.b.did, w.a.did);

    await follow(cast, w.from, w.b, w.a);
    await expectFollowing(w.from.follows, w.b.token, w.a.handle);
  } finally {
    cast.cleanup();
  }
});
