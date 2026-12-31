import { randomUUID } from "node:crypto";
import type { Post } from "typespec/hub/posts/posts";
import { IdempotencyKeyConflictError } from "typespec/problem/common";
import {
  InvalidJSONError,
  ValidationFailedError,
} from "typespec/problem/details";
import { AuthenticationRequiredError } from "typespec/problem/hub/authentication";
import {
  HubPostLimitReachedError,
  HubPostNotFoundError,
  HubPostRepeatRefusedError,
  HubPostUnavailableError,
} from "typespec/problem/hub/posts";
import {
  hubAuditEventsForActor,
  insertHubPosts,
  type TestTenant,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI } from "../lib/hub-api.ts";
import { setHubHome } from "../lib/hub-applicant.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import {
  Cast,
  expectList,
  expectNoContent,
  expectPost,
  expectProblem,
  expectRepeat,
  HubPostsAPI,
  HubQuotesAPI,
  HubRepeatsAPI,
  type PostUser,
  type RepeatOperation,
} from "../lib/hub-posts.ts";

interface Scenario {
  name: string;
  owner: TestTenant;
  repeater: TestTenant;
}

const scenarios: Scenario[] = [
  { name: "same region", owner: "sgp", repeater: "sgp" },
  { name: "cross region", owner: "sgp", repeater: "usa1" },
];

const allOperations: RepeatOperation[] = [
  "/posts/repeat",
  "/posts/undo-repeat",
];

const missingID = "0".repeat(20) + "a".repeat(20);
const idPattern = /^[0-9a-v]{20}[0-9a-z]{20}$/;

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
    posts: new HubPostsAPI(hub),
    quotes: new HubQuotesAPI(hub),
    repeats: new HubRepeatsAPI(hub),
    blocks: new HubBlocksAPI(hub),
  };
}

type Apis = ReturnType<typeof apis>;

/** A Silver post owner with a post, and a free-tier repeater. */
interface World {
  owner: PostUser;
  repeater: PostUser;
  post: Post;
  at: Apis;
  from: Apis;
}

async function world(
  cast: Cast,
  request: ConstructorParameters<typeof Cast>[0],
  scenario: Scenario,
): Promise<World> {
  const at = apis(request, scenario.owner);
  const from = apis(request, scenario.repeater);
  const owner = await cast.silver(scenario.owner, "Repeat Owner");
  const repeater = await cast.user(scenario.repeater, "Repeat Repeater");
  const post = await expectPost(
    await at.posts.create({ body: "The post" }, owner),
    201,
  );
  return { owner, repeater, post, at, from };
}

function repeatBody(w: World, post: Post = w.post, owner: PostUser = w.owner) {
  return { owner: owner.handle, post_id: post.post_id };
}

/** The post as `user` reads it from the owner's tenant. */
async function readPost(
  w: World,
  user: PostUser,
  api: Apis,
  post: Post = w.post,
  owner: PostUser = w.owner,
): Promise<Post> {
  return expectPost(
    await api.posts.get(
      { owner: owner.handle, post_id: post.post_id },
      user.token,
    ),
    200,
  );
}

/** The owner's tenant counts a Repeat only after `hub-post-repeated`
 * arrives (PST-RPT-007). */
async function awaitCount(
  w: World,
  count: number,
  post: Post = w.post,
  owner: PostUser = w.owner,
): Promise<void> {
  await expect
    .poll(
      async () => (await readPost(w, owner, w.at, post, owner)).repeat_count,
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(count);
}

for (const scenario of scenarios) {
  test(`repeat (${scenario.name}) answers 201 then 200 with one ID, counts once, marks viewer_repeated for the repeater only, and undo-repeat restores everything (PST-RPT-003, PST-RPT-004, PST-RPT-005, PST-RPT-007, PST-RPT-008)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      const first = await expectRepeat(
        await w.from.repeats.repeat(repeatBody(w), w.repeater),
        201,
      );
      expect(first.repeat_post_id).toMatch(idPattern);
      await awaitCount(w, 1);

      // A second Repeat answers the existing ID and writes nothing.
      const again = await expectRepeat(
        await w.from.repeats.repeat(repeatBody(w), w.repeater),
        200,
      );
      expect(again.repeat_post_id).toBe(first.repeat_post_id);
      await awaitCount(w, 1);

      // The repeater sees viewer_repeated; the owner does not.
      expect((await readPost(w, w.repeater, w.from)).viewer_repeated).toBe(
        true,
      );
      expect((await readPost(w, w.owner, w.at)).viewer_repeated).toBe(false);
      expect(
        hubAuditEventsForActor(
          w.repeater.did,
          "hub.post.repeated",
          w.repeater.tenant,
        ),
      ).toHaveLength(1);

      await expectNoContent(
        await w.from.repeats.undoRepeat(
          { post_id: w.post.post_id },
          w.repeater.token,
        ),
      );
      await awaitCount(w, 0);
      expect((await readPost(w, w.repeater, w.from)).viewer_repeated).toBe(
        false,
      );

      // A second undo changes nothing.
      await expectNoContent(
        await w.from.repeats.undoRepeat(
          { post_id: w.post.post_id },
          w.repeater.token,
        ),
      );
      expect(
        hubAuditEventsForActor(
          w.repeater.did,
          "hub.post.unrepeated",
          w.repeater.tenant,
        ),
      ).toHaveLength(1);

      // A Repeat after an undo is a new row.
      const renewed = await expectRepeat(
        await w.from.repeats.repeat(repeatBody(w), w.repeater),
        201,
      );
      expect(renewed.repeat_post_id).not.toBe(first.repeat_post_id);
      await awaitCount(w, 1);
    } finally {
      cast.cleanup();
    }
  });

  test(`repeat (${scenario.name}) repeats an own post and a quote post, and counts the owner's own Repeat (PST-RPT-001, PST-RPT-002, PST-RPT-007)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);

      // The owner repeats their own post.
      const own = await expectRepeat(
        await w.at.repeats.repeat(repeatBody(w), w.owner),
        201,
      );
      expect(own.repeat_post_id).toMatch(idPattern);
      await awaitCount(w, 1);
      expect((await readPost(w, w.owner, w.at)).viewer_repeated).toBe(true);

      // A quote post is a valid original.
      const quote = await expectPost(
        await w.from.quotes.create(
          {
            target: {
              type: "timeline_post",
              owner: w.owner.handle,
              post_id: w.post.post_id,
            },
            body: "A quote",
          },
          w.repeater,
        ),
        201,
      );
      const third = await cast.user(scenario.owner, "Repeat Third");
      const quoteBody = repeatBody(w, quote, w.repeater);
      const viaThird = await expectRepeat(
        await w.at.repeats.repeat(quoteBody, third),
        201,
      );
      expect(viaThird.repeat_post_id).toMatch(idPattern);
      await expect
        .poll(
          async () =>
            (await readPost(w, w.repeater, w.from, quote, w.repeater))
              .repeat_count,
          { timeout: 30_000, intervals: [500] },
        )
        .toBe(1);
    } finally {
      cast.cleanup();
    }
  });

  test(`repeat (${scenario.name}) refuses a blocked repeater, a missing or removed post, a reply, a Repeat ID, and an unknown owner, and keeps a Repeat after a block (PST-RPT-002, PST-RPT-003, PST-RPT-006)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    let owner: PostUser | undefined;
    try {
      const w = await world(cast, request, scenario);
      owner = w.owner;
      const attempt = (
        post: string = w.post.post_id,
        handle = w.owner.handle,
      ) => w.from.repeats.repeat({ owner: handle, post_id: post }, w.repeater);
      const kept = await expectRepeat(await attempt(), 201);
      await awaitCount(w, 1);

      // A block refuses new Repeats and keeps the existing one counted.
      await expectNoContent(
        await w.at.blocks.block({ user: w.repeater.handle }, w.owner.token),
      );
      await expectProblem(
        await w.from.repeats.repeat(repeatBody(w), w.repeater),
        403,
        HubPostRepeatRefusedError.type,
      );
      await awaitCount(w, 1);
      await expectNoContent(
        await w.at.blocks.unblock({ user: w.repeater.handle }, w.owner.token),
      );

      // Unknown and wrong targets.
      await expectProblem(
        await attempt(missingID),
        404,
        HubPostNotFoundError.type,
      );
      await expectProblem(
        await attempt(w.post.post_id, unknownHandle()),
        404,
        HubPostNotFoundError.type,
      );
      // A reply ID is no post, and a Repeat ID is not an original.
      await expectProblem(
        await attempt("1".repeat(20) + "b".repeat(20)),
        404,
        HubPostNotFoundError.type,
      );
      await expectProblem(
        await w.from.repeats.repeat(
          { owner: w.repeater.handle, post_id: kept.repeat_post_id },
          w.repeater,
        ),
        404,
        HubPostNotFoundError.type,
      );

      // PST-RPT-006: no post operation reaches a Repeat.
      const repeatID = kept.repeat_post_id;
      const mine = { owner: w.repeater.handle, post_id: repeatID };
      await expectProblem(
        await w.from.posts.get(mine, w.repeater.token),
        404,
        HubPostNotFoundError.type,
      );
      await expectProblem(
        await w.from.posts.remove({ post_id: repeatID }, w.repeater.token),
        404,
        HubPostNotFoundError.type,
      );
      await expectProblem(
        await w.from.posts.setReplies(
          { post_id: repeatID, allow_replies: true },
          w.repeater.token,
        ),
        404,
        HubPostNotFoundError.type,
      );
      await expectProblem(
        await w.from.posts.edit(
          { post_id: repeatID, body: "Words", revision: 1 },
          w.repeater.token,
        ),
        404,
        HubPostNotFoundError.type,
      );

      // A region that does not answer. A local owner is answered from its
      // own row, so only a remote one can be made unreachable.
      if (scenario.owner !== scenario.repeater) {
        setHubHome(w.owner.did, "gone");
        try {
          await expectProblem(
            await attempt(),
            503,
            HubPostUnavailableError.type,
          );
        } finally {
          setHubHome(w.owner.did, w.owner.tenant);
        }
      }

      // A removed post.
      await expectNoContent(
        await w.at.posts.remove({ post_id: w.post.post_id }, w.owner.token),
      );
      await expectProblem(await attempt(), 404, HubPostNotFoundError.type);
    } finally {
      if (owner !== undefined) setHubHome(owner.did, owner.tenant);
      cast.cleanup();
    }
  });

  test(`repeat (${scenario.name}) replays one Repeat for one Idempotency-Key, also while the owner's region does not answer, and refuses a changed body (PST-POS-013)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    let owner: PostUser | undefined;
    try {
      const w = await world(cast, request, scenario);
      owner = w.owner;
      const other = await expectPost(
        await w.at.posts.create({ body: "Another post" }, w.owner),
        201,
      );
      const key = cast.key(w.repeater);
      const body = repeatBody(w);
      const first = await expectRepeat(
        await w.from.repeats.repeat(body, w.repeater, key),
        201,
      );
      await awaitCount(w, 1);
      // A replay answers from the record and reads no original.
      setHubHome(w.owner.did, "gone");
      try {
        const replay = await expectRepeat(
          await w.from.repeats.repeat(body, w.repeater, key),
          201,
        );
        expect(replay).toEqual(first);
      } finally {
        setHubHome(w.owner.did, w.owner.tenant);
      }
      await expectProblem(
        await w.from.repeats.repeat(repeatBody(w, other), w.repeater, key),
        409,
        IdempotencyKeyConflictError.type,
      );
      const missing = await w.from.repeats.raw(
        "/posts/repeat",
        body,
        w.repeater.token,
      );
      await expectProblem(missing, 400, ValidationFailedError.type);
      expect((await missing.json()).fields).toEqual(["Idempotency-Key"]);
      await awaitCount(w, 1);
    } finally {
      if (owner !== undefined) setHubHome(owner.did, owner.tenant);
      cast.cleanup();
    }
  });
}

for (const scenario of scenarios) {
  test(`list (${scenario.name}) returns a next key and no posts for a page of dropped Repeats, and ends only without a key (PST-RPT-014)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      const second = await expectPost(
        await w.at.posts.create({ body: "The second post" }, w.owner),
        201,
      );
      const viewer = await cast.user(scenario.repeater, "Tab Viewer");
      await expectRepeat(
        await w.from.repeats.repeat(repeatBody(w), w.repeater),
        201,
      );
      await expectRepeat(
        await w.from.repeats.repeat(repeatBody(w, second), w.repeater),
        201,
      );
      await expectNoContent(
        await w.from.blocks.mute({ user: w.owner.handle }, viewer.token),
      );

      // Each page holds one Repeat, and the viewer muted its owner.
      const first = await expectList(
        await w.from.posts.list(
          { owner: w.repeater.handle, limit: 1 },
          viewer.token,
        ),
      );
      expect(first.posts).toEqual([]);
      expect(first.next_pagination_key).toBeDefined();
      const last = await expectList(
        await w.from.posts.list(
          {
            owner: w.repeater.handle,
            limit: 1,
            pagination_key: first.next_pagination_key!,
          },
          viewer.token,
        ),
      );
      expect(last.posts).toEqual([]);
      expect(last.next_pagination_key).toBeUndefined();
    } finally {
      cast.cleanup();
    }
  });

  test(`list (${scenario.name}) shows the repeater their own Repeat of an owner they muted or blocked, and of an owner who blocked them, and undo removes it (PST-RPT-014)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      const viewer = await cast.user(scenario.repeater, "Other Viewer");
      await expectRepeat(
        await w.from.repeats.repeat(repeatBody(w), w.repeater),
        201,
      );
      const tab = async (token: string): Promise<Post[]> =>
        (
          await expectList(
            await w.from.posts.list({ owner: w.repeater.handle }, token),
          )
        ).posts;
      const ownTab = () => tab(w.repeater.token);

      // A mute and a block by the repeater hide the Repeat from others and
      // not from the repeater.
      for (const [apply, lift] of [
        [w.from.blocks.mute, w.from.blocks.unmute],
        [w.from.blocks.block, w.from.blocks.unblock],
      ] as const) {
        await expectNoContent(
          await apply.call(
            w.from.blocks,
            { user: w.owner.handle },
            w.repeater.token,
          ),
        );
        const listed = await ownTab();
        expect(listed.map((post) => post.post_id)).toEqual([w.post.post_id]);
        expect(listed[0]!.viewer_repeated).toBe(true);
        expect(listed[0]!.repeated_by?.handle).toBe(w.repeater.handle);
        await expectNoContent(
          await lift.call(
            w.from.blocks,
            { user: w.owner.handle },
            w.repeater.token,
          ),
        );
      }

      // A viewer who muted the owner does not see it.
      await expectNoContent(
        await w.from.blocks.mute({ user: w.owner.handle }, viewer.token),
      );
      expect(await tab(viewer.token)).toEqual([]);

      // The owner blocks the repeater: the Repeat stays listed with the
      // block flag, and the repeater can undo it.
      await expectNoContent(
        await w.at.blocks.block({ user: w.repeater.handle }, w.owner.token),
      );
      // The block reaches the repeater's tenant by event.
      await expect
        .poll(async () => (await ownTab())[0]?.blocked_by_owner, {
          timeout: 30_000,
          intervals: [500],
        })
        .toBe(true);
      const blocked = await ownTab();
      expect(blocked.map((post) => post.post_id)).toEqual([w.post.post_id]);
      expect(blocked[0]!.viewer_repeated).toBe(true);
      const undone = await w.from.repeats.undoRepeat(
        { post_id: w.post.post_id },
        w.repeater.token,
      );
      expect(undone.status(), await undone.text()).toBe(204);
      expect(await ownTab()).toEqual([]);
    } finally {
      cast.cleanup();
    }
  });
}

for (const filler of [0, 99]) {
  test(`concurrent repeats of one post with different keys answer one 201 and the rest 200 with one ID, with ${filler} earlier posts (PST-RPT-004, PST-POS-003)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenarios[0]!);
      if (filler > 0) insertHubPosts(w.repeater.did, w.repeater.tenant, filler);
      const responses = await Promise.all(
        Array.from({ length: 5 }, () =>
          w.from.repeats.repeat(repeatBody(w), w.repeater),
        ),
      );
      const statuses = responses.map((response) => response.status());
      expect(statuses.filter((status) => status === 201)).toHaveLength(1);
      expect(statuses.filter((status) => status === 200)).toHaveLength(4);
      const bodies = await Promise.all(
        responses.map((response) => response.json()),
      );
      expect(new Set(bodies.map((body) => body.repeat_post_id)).size).toBe(1);
      await awaitCount(w, 1);
    } finally {
      cast.cleanup();
    }
  });
}

test("repeat counts toward the 100-post cap and answers 429 hub-post-limit-reached (PST-POS-003, PST-RPT-004)", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const w = await world(cast, request, scenarios[0]!);
    const other = await expectPost(
      await w.at.posts.create({ body: "Another post" }, w.owner),
      201,
    );
    // 99 fillers and one Repeat make 100; the next Repeat is refused.
    insertHubPosts(w.repeater.did, w.repeater.tenant, 99);
    await expectRepeat(
      await w.from.repeats.repeat(repeatBody(w), w.repeater),
      201,
    );
    await expectProblem(
      await w.from.repeats.repeat(repeatBody(w, other), w.repeater),
      429,
      HubPostLimitReachedError.type,
    );
    // A Repeat the caller already holds answers 200 and counts nothing.
    await expectRepeat(
      await w.from.repeats.repeat(repeatBody(w), w.repeater),
      200,
    );
    expect(
      hubAuditEventsForActor(
        w.repeater.did,
        "hub.post.repeated",
        w.repeater.tenant,
      ),
    ).toHaveLength(1);
    await awaitCount(w, 1);
  } finally {
    cast.cleanup();
  }
});

test("repeat operations refuse a missing session, bad JSON, and invalid input (PST-RPT-003, PST-RPT-005)", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const api = apis(request, "sgp");
    const user = await cast.user("sgp", "Validation User");
    const valid: Record<RepeatOperation, unknown> = {
      "/posts/repeat": { owner: user.handle, post_id: missingID },
      "/posts/undo-repeat": { post_id: missingID },
    };
    for (const operation of allOperations) {
      await expectProblem(
        await api.repeats.raw(operation, valid[operation]),
        401,
        AuthenticationRequiredError.type,
      );
      await expectProblem(
        await api.repeats.rawJSON(operation, "{not json", user.token),
        400,
        InvalidJSONError.type,
      );
    }
    const invalid: [RepeatOperation, unknown][] = [
      ["/posts/repeat", { owner: user.handle, post_id: "short" }],
      ["/posts/repeat", { owner: user.handle }],
      ["/posts/repeat", { post_id: missingID }],
      ["/posts/repeat", { owner: "api", post_id: missingID }],
      ["/posts/repeat", {}],
      ["/posts/undo-repeat", { post_id: "short" }],
      ["/posts/undo-repeat", {}],
    ];
    for (const [operation, body] of invalid) {
      const response =
        operation === "/posts/repeat"
          ? await api.repeats.raw(operation, body, user.token, cast.key(user))
          : await api.repeats.raw(operation, body, user.token);
      await expectProblem(response, 400, ValidationFailedError.type);
    }
    // An undo with no live Repeat is a no-op.
    await expectNoContent(
      await api.repeats.undoRepeat({ post_id: missingID }, user.token),
    );
  } finally {
    cast.cleanup();
  }
});
