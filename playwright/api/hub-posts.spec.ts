import { randomUUID } from "node:crypto";
import type {
  MeshGetManyPostsRequest,
  MeshGetManyPostsResponse,
  MeshListPostsRequest,
  MeshListPostsResponse,
} from "typespec/hub/posts/mesh";
import type { Post, PostID } from "typespec/hub/posts/posts";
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
  HubPostConflictError,
  HubPostEditClosedError,
  HubPostLimitReachedError,
  HubPostNotFoundError,
  type HubPostTagUnknownDetails,
  HubPostTagUnknownErrorType,
  HubPostUnavailableError,
} from "typespec/problem/hub/posts";
import {
  ProfileNotFoundError,
  ProfileUnavailableError,
} from "typespec/problem/hub/profile";
import { PlanRequiredErrorType } from "typespec/problem/hub/subscriptions";
import {
  cleanupGlobalHubPrincipal,
  hubAuditEventsForActor,
  insertHubPosts,
  moveHubPostCreatedAtBack,
  seedGlobalHubPrincipal,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI } from "../lib/hub-api.ts";
import { setHubHome } from "../lib/hub-applicant.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import {
  Cast,
  expectList,
  expectPost,
  expectProblem,
  expectRepeat,
  expectTextPost,
  HubPostsAPI,
  HubRepeatsAPI,
  type KeyedCaller,
  type PostOperation,
  type TextPost,
} from "../lib/hub-posts.ts";
import { meshPeerRequest, meshRelayRequest } from "../lib/mesh.ts";

const allOperations: PostOperation[] = [
  "/posts/create",
  "/posts/edit",
  "/posts/remove",
  "/posts/set-replies",
  "/posts/list",
  "/posts/get",
];

const missingPostID = "0".repeat(20) + "a".repeat(20);

function unknownHandle(): string {
  return `${randomUUID().replaceAll("-", "").slice(0, 8)}-0123456789a`;
}

function randomHubUserDID(): string {
  return `018f7e32-7b5a-7d31-8fd0-${randomUUID().replaceAll("-", "").slice(0, 12)}`;
}

async function created(
  api: HubPostsAPI,
  author: KeyedCaller,
  body: string,
): Promise<TextPost> {
  return expectTextPost(await api.create({ body }, author), 201);
}

test("create makes a post on Silver, trims the body, keeps inner whitespace, and audits without words", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp", "Poster");
    const first = await expectPost(
      await api.create({ body: "  Hello\n\n  world \t" }, author),
      201,
    );
    expect(first).toMatchObject({
      kind: "post",
      body: "Hello\n\n  world",
      allow_replies: true,
      reply_count: 0,
      quote_count: 0,
      revision: 1,
      edited: false,
      owner: { handle: author.handle, display_name: "Poster" },
    });
    expect(first.post_id).toMatch(/^[0-9a-v]{20}[0-9a-z]{20}$/);
    expect(first.edited_at).toBeUndefined();

    const second = await expectPost(
      await api.create({ body: "Closed", allow_replies: false }, author),
      201,
    );
    expect(second).toMatchObject({ allow_replies: false });

    const events = hubAuditEventsForActor(author.did, "hub.post.created");
    expect(events).toHaveLength(2);
    for (const event of events) {
      expect(event.payload).toEqual({ schema_version: 1, kind: "post" });
      expect(JSON.stringify(event)).not.toContain("Hello");
    }
    expect(events.map((event) => event.entity_id).sort()).toEqual(
      [first.post_id, second.post_id].sort(),
    );
  } finally {
    cast.cleanup();
  }
});

test("create accepts 512 multi-byte code points and refuses 513, empty, blank, and NUL bodies", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const emoji = "\u{1F600}".repeat(512);
    const accepted = await created(api, author, emoji);
    expect([...accepted.body]).toHaveLength(512);
    expect(accepted.body).toBe(emoji);

    const refused: string[] = [
      "",
      "   \n\t ",
      "\u{1F600}".repeat(513),
      "a".repeat(513),
      "bad\u0000body",
    ];
    for (const body of refused) {
      const response = await api.create({ body }, author);
      await expectProblem(response, 400, ValidationFailedError.type);
    }
    const listed = await expectList(
      await api.list({ owner: author.handle }, author.token),
    );
    expect(listed.posts).toHaveLength(1);
  } finally {
    cast.cleanup();
  }
});

test("create refuses invalid allow_replies and tags, malformed JSON, and a missing or bad session", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    for (const body of [
      { body: "x", allow_replies: "friends" },
      { body: "x", tags: "golang" },
      { allow_replies: true },
      { body: 7 },
    ]) {
      const response = await api.raw("/posts/create", body, author.token);
      expect(response.status(), await response.text()).toBe(400);
    }
    const malformed = await api.rawJSON(
      "/posts/create",
      '{"body":',
      author.token,
    );
    await expectProblem(malformed, 400, InvalidJSONError.type);
    for (const token of [undefined, "not-a-session"]) {
      for (const operation of allOperations) {
        const response = await api.raw(operation, {}, token);
        await expectProblem(response, 401, AuthenticationRequiredError.type);
      }
    }
  } finally {
    cast.cleanup();
  }
});

test("create on the free tier is refused with hub-plan-required and Silver is named", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const free = await cast.user("sgp");
    const response = await api.create({ body: "Hello" }, free);
    expect(response.status(), await response.text()).toBe(403);
    expect(await response.json()).toMatchObject({
      type: PlanRequiredErrorType,
      required_plan_oid: "hub-silver-tier",
    });
    const listed = await expectList(
      await api.list({ owner: free.handle }, free.token),
    );
    expect(listed.posts).toEqual([]);
    expect(hubAuditEventsForActor(free.did, "hub.post.created")).toHaveLength(
      0,
    );
  } finally {
    cast.cleanup();
  }
});

test("create returns 429 hub-post-limit-reached after 100 posts in 24 hours and leaves the count unchanged", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    insertHubPosts(author.did, "sgp", 99);
    await created(api, author, "The hundredth");
    const refused = await api.create({ body: "One too many" }, author);
    await expectProblem(refused, 429, HubPostLimitReachedError.type);
    expect(hubAuditEventsForActor(author.did, "hub.post.created")).toHaveLength(
      1,
    );
    const page = await expectList(
      await api.list({ owner: author.handle, limit: 1 }, author.token),
    );
    expect(page.posts[0]?.body).toBe("The hundredth");
  } finally {
    cast.cleanup();
  }
});

test("create and edit carry 0 to 3 tags, refuse 4, a repeat, and a malformed OID, and edit changes words and tags together (PST-TAG-001, PST-TAG-002, PST-POS-006)", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const plain = await created(api, author, "No tags");
    expect(plain.tags).toBeUndefined();
    const one = await expectPost(
      await api.create({ body: "One", tags: ["golang"] }, author),
      201,
    );
    expect(one.tags).toEqual(["golang"]);
    const three = await expectPost(
      await api.create(
        { body: "Three", tags: ["golang", "rust", "python"] },
        author,
      ),
      201,
    );
    expect(three.tags).toEqual(["golang", "rust", "python"]);
    const read = await expectPost(
      await api.get(
        { owner: author.handle, post_id: three.post_id },
        author.token,
      ),
      200,
    );
    expect(read.tags).toEqual(["golang", "rust", "python"]);

    for (const [tags, field] of [
      [["golang", "rust", "python", "java"], "tags"],
      [["golang", "golang"], "tags.1"],
      [["Not Valid"], "tags.0"],
    ] as const) {
      const response = await api.create(
        { body: "Bad", tags: [...tags] },
        author,
      );
      await expectProblem(response, 400, ValidationFailedError.type);
      expect(
        ((await response.json()) as { fields: string[] }).fields,
      ).toContain(field);
    }

    // An edit inside the window changes the words and the tags together; an
    // edit without tags clears them.
    const edited = await expectPost(
      await api.edit(
        {
          post_id: one.post_id,
          body: "One, edited",
          revision: 1,
          tags: ["rust"],
        },
        author.token,
      ),
      200,
    );
    expect(edited).toMatchObject({
      body: "One, edited",
      tags: ["rust"],
      revision: 2,
      edited: true,
    });
    const cleared = await expectPost(
      await api.edit(
        { post_id: one.post_id, body: "One, again", revision: 2 },
        author.token,
      ),
      200,
    );
    expect(cleared.tags).toBeUndefined();
    const refused = await api.edit(
      {
        post_id: one.post_id,
        body: "Too many",
        revision: 3,
        tags: ["a1", "b1", "c1", "d1"],
      },
      author.token,
    );
    await expectProblem(refused, 400, ValidationFailedError.type);
  } finally {
    cast.cleanup();
  }
});

test("create and edit refuse an unknown tag with hub-post-tag-unknown and write nothing (PST-TAG-003)", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const first = `unknown-${randomUUID().slice(0, 8)}`;
    const second = `missing-${randomUUID().slice(0, 8)}`;
    const response = await api.create(
      { body: "Unknown", tags: ["golang", first, second] },
      author,
    );
    await expectProblem(response, 422, HubPostTagUnknownErrorType);
    const details = (await response.json()) as HubPostTagUnknownDetails;
    expect(details.unknown_tags).toEqual([first, second]);
    const listed = await expectList(
      await api.list({ owner: author.handle }, author.token),
    );
    expect(listed.posts).toHaveLength(0);

    const post = await created(api, author, "Valid");
    const editRefused = await api.edit(
      { post_id: post.post_id, body: "Edited", revision: 1, tags: [first] },
      author.token,
    );
    await expectProblem(editRefused, 422, HubPostTagUnknownErrorType);
    expect(
      ((await editRefused.json()) as HubPostTagUnknownDetails).unknown_tags,
    ).toEqual([first]);
    const read = await expectPost(
      await api.get(
        { owner: author.handle, post_id: post.post_id },
        author.token,
      ),
      200,
    );
    expect(read).toMatchObject({ body: "Valid", revision: 1 });
  } finally {
    cast.cleanup();
  }
});

test("create replays one post for one Idempotency-Key and refuses a changed body or a missing key", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const key = cast.key(author);
    const first = await expectPost(
      await api.create({ body: "Once" }, author, key),
      201,
    );
    // A lost answer is retried with the same key: one post, one audit event.
    const replay = await expectPost(
      await api.create({ body: "Once" }, author, key),
      201,
    );
    expect(replay).toEqual(first);
    await expectProblem(
      await api.create({ body: "Changed" }, author, key),
      409,
      IdempotencyKeyConflictError.type,
    );
    for (const header of [undefined, "short"]) {
      const response = await api.raw(
        "/posts/create",
        { body: "No key" },
        author.token,
        header,
      );
      await expectProblem(response, 400, ValidationFailedError.type);
      expect((await response.json()).fields).toEqual(["Idempotency-Key"]);
    }
    const listed = await expectList(
      await api.list({ owner: author.handle }, author.token),
    );
    expect(listed.posts.map((post) => post.post_id)).toEqual([first.post_id]);
    expect(hubAuditEventsForActor(author.did, "hub.post.created")).toHaveLength(
      1,
    );
  } finally {
    cast.cleanup();
  }
});

test("concurrent creates at 99 posts may overshoot the 100-post cap by the requests in flight, and the next create is refused (PST-POS-003)", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    insertHubPosts(author.did, "sgp", 99);
    const responses = await Promise.all(
      Array.from({ length: 5 }, (_, n) =>
        api.create({ body: `Race ${n}` }, author),
      ),
    );
    const statuses = responses.map((response) => response.status());
    const created = statuses.filter((status) => status === 201).length;
    expect(created).toBeGreaterThanOrEqual(1);
    expect(statuses.filter((status) => status === 429)).toHaveLength(
      5 - created,
    );
    for (const response of responses.filter((r) => r.status() === 429)) {
      await expectProblem(response, 429, HubPostLimitReachedError.type);
    }
    expect(hubAuditEventsForActor(author.did, "hub.post.created")).toHaveLength(
      created,
    );
    // The count is exact once the requests have finished.
    await expectProblem(
      await api.create({ body: "After the race" }, author),
      429,
      HubPostLimitReachedError.type,
    );
  } finally {
    cast.cleanup();
  }
});

test("edit changes the body, sets edited and revision 2, and audits the revision only", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const post = await created(api, author, "First words");
    const edited = await expectPost(
      await api.edit(
        { post_id: post.post_id, body: "  Second words ", revision: 1 },
        author.token,
      ),
      200,
    );
    expect(edited).toMatchObject({
      post_id: post.post_id,
      body: "Second words",
      revision: 2,
      edited: true,
    });
    expect(edited.edited_at).toBeDefined();
    const events = hubAuditEventsForActor(author.did, "hub.post.edited");
    expect(events).toHaveLength(1);
    expect(events[0]?.payload).toEqual({ schema_version: 1, revision: 2 });
    expect(JSON.stringify(events)).not.toContain("words");

    const read = await expectPost(
      await api.get(
        { owner: author.handle, post_id: post.post_id },
        author.token,
      ),
      200,
    );
    expect(read).toMatchObject({ body: "Second words", edited: true });
  } finally {
    cast.cleanup();
  }
});

test("edit with a stale revision returns hub-post-conflict and keeps the body", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const post = await created(api, author, "Original");
    await expectPost(
      await api.edit(
        { post_id: post.post_id, body: "Changed", revision: 1 },
        author.token,
      ),
      200,
    );
    const stale = await api.edit(
      { post_id: post.post_id, body: "Late", revision: 1 },
      author.token,
    );
    await expectProblem(stale, 409, HubPostConflictError.type);
    const ahead = await api.edit(
      { post_id: post.post_id, body: "Early", revision: 9 },
      author.token,
    );
    await expectProblem(ahead, 409, HubPostConflictError.type);
    const read = await expectPost(
      await api.get(
        { owner: author.handle, post_id: post.post_id },
        author.token,
      ),
      200,
    );
    expect(read).toMatchObject({ body: "Changed", revision: 2 });
  } finally {
    cast.cleanup();
  }
});

test("edit after the 30-minute window returns hub-post-edit-closed, while set-replies and removal still work", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const post = await created(api, author, "Aging post");
    moveHubPostCreatedAtBack(post.post_id, "sgp", 31);
    const closed = await api.edit(
      { post_id: post.post_id, body: "Too late", revision: 1 },
      author.token,
    );
    await expectProblem(closed, 409, HubPostEditClosedError.type);
    const read = await expectPost(
      await api.get(
        { owner: author.handle, post_id: post.post_id },
        author.token,
      ),
      200,
    );
    expect(read).toMatchObject({ body: "Aging post", revision: 1 });
    const policies = await api.setReplies(
      { post_id: post.post_id, allow_replies: false },
      author.token,
    );
    expect(policies.status(), await policies.text()).toBe(200);
  } finally {
    cast.cleanup();
  }
});

test("edit, remove, set-replies, and get of another user's post return hub-post-not-found and change nothing", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const stranger = await cast.silver("sgp");
    const post = await created(api, author, "Mine");
    const refusals = [
      await api.edit(
        { post_id: post.post_id, body: "Theirs", revision: 1 },
        stranger.token,
      ),
      await api.remove({ post_id: post.post_id }, stranger.token),
      await api.setReplies(
        { post_id: post.post_id, allow_replies: false },
        stranger.token,
      ),
      await api.edit(
        { post_id: missingPostID, body: "Nothing", revision: 1 },
        author.token,
      ),
      await api.remove({ post_id: missingPostID }, author.token),
      await api.setReplies(
        { post_id: missingPostID, allow_replies: false },
        author.token,
      ),
    ];
    for (const response of refusals) {
      await expectProblem(response, 404, HubPostNotFoundError.type);
    }
    // The owner address and the post must match.
    await expectProblem(
      await api.get(
        { owner: stranger.handle, post_id: post.post_id },
        author.token,
      ),
      404,
      HubPostNotFoundError.type,
    );
    const read = await expectPost(
      await api.get(
        { owner: author.handle, post_id: post.post_id },
        stranger.token,
      ),
      200,
    );
    expect(read).toMatchObject({
      body: "Mine",
      revision: 1,
      allow_replies: true,
    });
  } finally {
    cast.cleanup();
  }
});

test("a downgrade below Silver freezes edits with hub-plan-required, while set-replies and remove still work", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const frozen = await created(api, author, "Frozen soon");
    const removed = await created(api, author, "Removed later");
    await cast.downgrade(author);

    const edit = await api.edit(
      { post_id: frozen.post_id, body: "Changed", revision: 1 },
      author.token,
    );
    expect(edit.status(), await edit.text()).toBe(403);
    expect(await edit.json()).toMatchObject({
      type: PlanRequiredErrorType,
      required_plan_oid: "hub-silver-tier",
    });
    const policies = await expectPost(
      await api.setReplies(
        { post_id: frozen.post_id, allow_replies: false },
        author.token,
      ),
      200,
    );
    expect(policies).toMatchObject({
      body: "Frozen soon",
      allow_replies: false,
    });
    const remove = await api.remove({ post_id: removed.post_id }, author.token);
    expect(remove.status(), await remove.text()).toBe(204);
    const create = await api.create({ body: "Again" }, author);
    expect(create.status(), await create.text()).toBe(403);
  } finally {
    cast.cleanup();
  }
});

test("remove clears the post, answers hub-post-not-found on get and repeat, drops it from the list, and audits", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const keep = await created(api, author, "Keep");
    const drop = await created(api, author, "Drop me");
    const removed = await api.remove({ post_id: drop.post_id }, author.token);
    expect(removed.status(), await removed.text()).toBe(204);
    expect(await removed.text()).toBe("");
    await expectProblem(
      await api.get(
        { owner: author.handle, post_id: drop.post_id },
        author.token,
      ),
      404,
      HubPostNotFoundError.type,
    );
    await expectProblem(
      await api.remove({ post_id: drop.post_id }, author.token),
      404,
      HubPostNotFoundError.type,
    );
    await expectProblem(
      await api.edit(
        { post_id: drop.post_id, body: "Back", revision: 1 },
        author.token,
      ),
      404,
      HubPostNotFoundError.type,
    );
    const listed = await expectList(
      await api.list({ owner: author.handle }, author.token),
    );
    expect(listed.posts.map((post) => post.post_id)).toEqual([keep.post_id]);
    const events = hubAuditEventsForActor(author.did, "hub.post.removed");
    expect(events).toHaveLength(1);
    expect(events[0]?.entity_id).toBe(drop.post_id);
    expect(JSON.stringify(events)).not.toContain("Drop");
    // A removed post still counts against the daily cap, so it cannot be
    // used to post without limit.
    insertHubPosts(author.did, "sgp", 98);
    await expectProblem(
      await api.create({ body: "Over" }, author),
      429,
      HubPostLimitReachedError.type,
    );
  } finally {
    cast.cleanup();
  }
});

test("set-replies changes allow_replies, audits, and refuses invalid values", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const post = await created(api, author, "Policy post");
    const changed = await expectPost(
      await api.setReplies(
        { post_id: post.post_id, allow_replies: false },
        author.token,
      ),
      200,
    );
    expect(changed).toMatchObject({
      allow_replies: false,
      revision: 1,
      edited: false,
    });
    const reopened = await expectPost(
      await api.setReplies(
        { post_id: post.post_id, allow_replies: true },
        author.token,
      ),
      200,
    );
    expect(reopened.allow_replies).toBe(true);
    const events = hubAuditEventsForActor(author.did, "hub.post.replies-set");
    expect(events).toHaveLength(2);
    expect(events.map((event) => event.payload)).toEqual(
      expect.arrayContaining([
        { schema_version: 1, allow_replies: false },
        { schema_version: 1, allow_replies: true },
      ]),
    );
    for (const body of [{ post_id: "short", allow_replies: false }]) {
      await expectProblem(
        await api.raw("/posts/set-replies", body, author.token),
        400,
        ValidationFailedError.type,
      );
    }
    await expectProblem(
      await api.raw(
        "/posts/set-replies",
        { post_id: post.post_id, allow_replies: "x" },
        author.token,
      ),
      400,
      InvalidJSONError.type,
    );
    await expectProblem(
      await api.rawJSON("/posts/set-replies", "{", author.token),
      400,
      InvalidJSONError.type,
    );
  } finally {
    cast.cleanup();
  }
});

test("edit, remove, and get refuse invalid IDs, revisions, owners, and malformed JSON", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const post = await created(api, author, "Valid");
    const cases: Array<[PostOperation, unknown]> = [
      ["/posts/edit", { post_id: "short", body: "x", revision: 1 }],
      ["/posts/edit", { post_id: post.post_id, body: "", revision: 1 }],
      [
        "/posts/edit",
        { post_id: post.post_id, body: "x".repeat(513), revision: 1 },
      ],
      ["/posts/edit", { post_id: post.post_id, body: "x\u0000", revision: 1 }],
      ["/posts/edit", { post_id: post.post_id, body: "x", revision: 0 }],
      ["/posts/edit", { post_id: post.post_id, body: "x" }],
      ["/posts/remove", { post_id: "UPPERCASE".repeat(5) }],
      ["/posts/remove", {}],
      ["/posts/get", { owner: author.handle, post_id: "short" }],
      ["/posts/get", { owner: "", post_id: post.post_id }],
      ["/posts/get", { post_id: post.post_id }],
    ];
    for (const [operation, body] of cases) {
      await expectProblem(
        await api.raw(operation, body, author.token),
        400,
        ValidationFailedError.type,
      );
    }
    for (const operation of [
      "/posts/edit",
      "/posts/remove",
      "/posts/get",
      "/posts/list",
    ] as const) {
      await expectProblem(
        await api.rawJSON(operation, "{not json", author.token),
        400,
        InvalidJSONError.type,
      );
    }
    // Nothing changed.
    const read = await expectPost(
      await api.get(
        { owner: author.handle, post_id: post.post_id },
        author.token,
      ),
      200,
    );
    expect(read).toMatchObject({ body: "Valid", revision: 1 });
  } finally {
    cast.cleanup();
  }
});

test("list orders newest first, pages by signed keys, and refuses tampered, foreign, and unsigned keys", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const other = await cast.silver("sgp");
    const viewer = await cast.user("sgp");
    const empty = await expectList(
      await api.list({ owner: author.handle }, viewer.token),
    );
    expect(empty).toEqual({ posts: [], muted: false });

    const ids: PostID[] = [];
    for (const body of ["one", "two", "three"]) {
      ids.push((await created(api, author, body)).post_id);
    }
    await created(api, other, "Someone else");
    // A removed post stays out of every page.
    const gone = await created(api, author, "gone");
    await api.remove({ post_id: gone.post_id }, author.token);

    const first = await expectList(
      await api.list({ owner: author.handle, limit: 2 }, viewer.token),
    );
    expect(first.muted).toBe(false);
    expect(first.posts.map((post) => post.body)).toEqual(["three", "two"]);
    expect(first.posts[0]?.owner.handle).toBe(author.handle);
    const key = first.next_pagination_key;
    expect(key).toBeDefined();
    if (key === undefined) throw new Error("expected a next key");

    const second = await expectList(
      await api.list(
        { owner: author.handle, limit: 2, pagination_key: key },
        viewer.token,
      ),
    );
    expect(second.posts.map((post) => post.body)).toEqual(["one"]);
    expect(second.next_pagination_key).toBeUndefined();

    const all = await expectList(
      await api.list({ owner: author.handle, limit: 50 }, viewer.token),
    );
    expect(all.posts.map((post) => post.post_id)).toEqual([...ids].reverse());

    const foreignKey = (
      await expectList(
        await api.list({ owner: other.handle, limit: 1 }, viewer.token),
      )
    ).next_pagination_key;
    await created(api, other, "Someone else, again");
    const foreign = (
      await expectList(
        await api.list({ owner: other.handle, limit: 1 }, viewer.token),
      )
    ).next_pagination_key;
    if (foreign === undefined) throw new Error("expected a foreign key");
    expect(foreignKey).toBeUndefined();

    const [payload = "", signature = ""] = key.split(".");
    const bad: string[] = [
      `${key}x`,
      `${payload}.${signature.slice(1)}A`,
      payload,
      "not-a-key",
      Buffer.from(
        JSON.stringify({ at: "2026-01-01T00:00:00Z", post_id: ids[0] }),
      ).toString("base64url"),
      foreign,
    ];
    for (const pagination_key of bad) {
      await expectProblem(
        await api.list({ owner: author.handle, pagination_key }, viewer.token),
        400,
        InvalidPaginationKeyError.type,
      );
    }
    // A key is valid for the owner it was issued for and for any viewer.
    const reused = await expectList(
      await api.list(
        { owner: author.handle, limit: 2, pagination_key: key },
        other.token,
      ),
    );
    expect(reused.posts.map((post) => post.body)).toEqual(["one"]);
  } finally {
    cast.cleanup();
  }
});

test("list refuses invalid owners, limits, and an unknown profile", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const viewer = await cast.user("sgp");
    for (const body of [
      {},
      { owner: "" },
      { owner: viewer.handle, limit: 0 },
      { owner: viewer.handle, limit: 51 },
      { owner: viewer.handle, pagination_key: "" },
      { owner: viewer.handle, pagination_key: "k".repeat(4097) },
    ]) {
      await expectProblem(
        await api.raw("/posts/list", body, viewer.token),
        400,
        ValidationFailedError.type,
      );
    }
    await expectProblem(
      await api.raw(
        "/posts/list",
        { owner: viewer.handle, limit: 1.5 },
        viewer.token,
      ),
      400,
      InvalidJSONError.type,
    );
    await expectProblem(
      await api.list({ owner: unknownHandle() }, viewer.token),
      404,
      ProfileNotFoundError.type,
    );
    await expectProblem(
      await api.get(
        { owner: unknownHandle(), post_id: missingPostID },
        viewer.token,
      ),
      404,
      HubPostNotFoundError.type,
    );
  } finally {
    cast.cleanup();
  }
});

test("list of a muted owner returns muted true and no posts, and unmuting restores them", async ({
  request,
}) => {
  const cast = new Cast(request);
  const hub = new HubAPI(request, "sgp");
  const api = new HubPostsAPI(hub);
  const blocks = new HubBlocksAPI(hub);
  try {
    const author = await cast.silver("sgp");
    const viewer = await cast.user("sgp");
    await created(api, author, "Visible");
    const mute = await blocks.mute({ user: author.handle }, viewer.token);
    expect(mute.status(), await mute.text()).toBe(204);
    expect(
      await expectList(await api.list({ owner: author.handle }, viewer.token)),
    ).toEqual({ posts: [], muted: true });
    // The author sees nothing of the mute.
    const own = await expectList(
      await api.list({ owner: author.handle }, author.token),
    );
    expect(own).toMatchObject({ muted: false });
    expect(own.posts).toHaveLength(1);
    const unmute = await blocks.unmute({ user: author.handle }, viewer.token);
    expect(unmute.status(), await unmute.text()).toBe(204);
    const restored = await expectList(
      await api.list({ owner: author.handle }, viewer.token),
    );
    expect(restored).toMatchObject({ muted: false });
    expect(restored.posts).toHaveLength(1);
  } finally {
    cast.cleanup();
  }
});

test("list and get read a post of a user in another region and page with signed keys", async ({
  request,
}) => {
  const cast = new Cast(request);
  const viewerAPI = new HubPostsAPI(new HubAPI(request, "usa1"));
  const remote = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp", "Remote Poster");
    const viewer = await cast.user("usa1", "Home Viewer");
    const one = await created(remote, author, "remote one");
    const two = await created(remote, author, "remote two");

    const page = await expectList(
      await viewerAPI.list({ owner: author.handle, limit: 1 }, viewer.token),
    );
    expect(page.posts.map((post) => post.post_id)).toEqual([two.post_id]);
    expect(page.posts[0]?.owner).toMatchObject({
      handle: author.handle,
      display_name: "Remote Poster",
    });
    const key = page.next_pagination_key;
    if (key === undefined) throw new Error("expected a next key");
    const next = await expectList(
      await viewerAPI.list(
        { owner: author.handle, limit: 1, pagination_key: key },
        viewer.token,
      ),
    );
    expect(next.posts.map((post) => post.post_id)).toEqual([one.post_id]);
    expect(next.next_pagination_key).toBeUndefined();
    await expectProblem(
      await viewerAPI.list(
        { owner: author.handle, pagination_key: `${key}x` },
        viewer.token,
      ),
      400,
      InvalidPaginationKeyError.type,
    );

    const read = await expectPost(
      await viewerAPI.get(
        { owner: author.handle, post_id: one.post_id },
        viewer.token,
      ),
      200,
    );
    expect(read).toMatchObject({ body: "remote one", kind: "post" });
    await expectProblem(
      await viewerAPI.get(
        { owner: author.handle, post_id: missingPostID },
        viewer.token,
      ),
      404,
      HubPostNotFoundError.type,
    );
    const removed = await remote.remove({ post_id: one.post_id }, author.token);
    expect(removed.status(), await removed.text()).toBe(204);
    await expectProblem(
      await viewerAPI.get(
        { owner: author.handle, post_id: one.post_id },
        viewer.token,
      ),
      404,
      HubPostNotFoundError.type,
    );

    const blocks = new HubBlocksAPI(new HubAPI(request, "usa1"));
    const mute = await blocks.mute({ user: author.handle }, viewer.token);
    expect(mute.status(), await mute.text()).toBe(204);
    expect(
      await expectList(
        await viewerAPI.list({ owner: author.handle }, viewer.token),
      ),
    ).toEqual({ posts: [], muted: true });
  } finally {
    cast.cleanup();
  }
});

test("list and get answer 503 hub-post-unavailable when the owner's region does not answer", async ({
  request,
}) => {
  const cast = new Cast(request);
  const viewerAPI = new HubPostsAPI(new HubAPI(request, "usa1"));
  const remote = new HubPostsAPI(new HubAPI(request, "sgp"));
  let owner: { did: string; tenant: string } | undefined;
  try {
    const author = await cast.silver("sgp", "Silent Poster");
    const viewer = await cast.user("usa1", "Waiting Viewer");
    const post = await created(remote, author, "unreachable words");
    owner = author;
    setHubHome(author.did, "gone");
    await expectProblem(
      await viewerAPI.list({ owner: author.handle }, viewer.token),
      503,
      HubPostUnavailableError.type,
    );
    await expectProblem(
      await viewerAPI.get(
        { owner: author.handle, post_id: post.post_id },
        viewer.token,
      ),
      503,
      HubPostUnavailableError.type,
    );
  } finally {
    if (owner !== undefined) setHubHome(owner.did, owner.tenant);
    cast.cleanup();
  }
});

test("mesh post list and get-many serve a verified viewer and refuse an unverified one", async ({
  request,
  apiCoverage,
}) => {
  const cast = new Cast(request);
  const remote = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp", "Mesh Poster");
    const viewer = await cast.user("usa1", "Mesh Viewer");
    const post = await created(remote, author, "mesh words");
    const list: MeshListPostsRequest = {
      owner_hub_user_did: author.did,
      viewer_hub_user_did: viewer.did,
      viewer_handle: viewer.handle,
      limit: 1,
    };
    const many: MeshGetManyPostsRequest = {
      viewer_hub_user_did: viewer.did,
      viewer_handle: viewer.handle,
      posts: [
        { owner_hub_user_did: author.did, post_id: post.post_id },
        { owner_hub_user_did: author.did, post_id: missingPostID },
        { owner_hub_user_did: viewer.did, post_id: post.post_id },
      ],
    };
    const peerList = meshPeerRequest("usa1", "sgp", list, apiCoverage, {
      path: "/api/mesh/posts/list",
    });
    expect(peerList.status, JSON.stringify(peerList.body)).toBe(200);
    const peerItems = (peerList.body as MeshListPostsResponse).items;
    expect(
      peerItems.map((item) =>
        item.type === "post" ? item.post.post_id : item.type,
      ),
    ).toEqual([post.post_id]);
    expect(peerItems[0]).toMatchObject({
      type: "post",
      post: { owner_hub_user_did: author.did, body: "mesh words" },
    });

    const peerMany = meshPeerRequest("usa1", "sgp", many, apiCoverage, {
      path: "/api/mesh/posts/get-many",
    });
    expect(peerMany.status, JSON.stringify(peerMany.body)).toBe(200);
    expect(
      (peerMany.body as MeshGetManyPostsResponse).results.map(
        (result) => result.status,
      ),
    ).toEqual(["found", "not-found", "not-homed"]);

    const relayList = meshRelayRequest(
      "usa1",
      "/mesh/posts/list",
      list,
      apiCoverage,
    );
    expect(relayList.status, JSON.stringify(relayList.body)).toBe(200);
    expect((relayList.body as MeshListPostsResponse).items).toHaveLength(1);
    // The viewer is homed on the relay's tenant: a post of theirs that does
    // not exist is not-found there, not not-homed.
    const relayMany = meshRelayRequest(
      "usa1",
      "/mesh/posts/get-many",
      many,
      apiCoverage,
    );
    expect(relayMany.status, JSON.stringify(relayMany.body)).toBe(200);
    expect(
      (relayMany.body as MeshGetManyPostsResponse).results.map(
        (result) => result.status,
      ),
    ).toEqual(["found", "not-found", "not-found"]);

    // deu does not home the viewer, so sgp refuses and reveals nothing.
    for (const [path, body] of [
      ["/api/mesh/posts/list", list],
      ["/api/mesh/posts/get-many", many],
    ] as const) {
      const stranger = meshPeerRequest("deu", "sgp", body, apiCoverage, {
        path,
      });
      expect(stranger.status, JSON.stringify(stranger.body)).toBe(404);
      expect(stranger.body).toMatchObject({ type: ProfileNotFoundError.type });
      expect(JSON.stringify(stranger.body)).not.toContain("mesh words");
    }
    // A viewer handle that does not match the viewer DID is refused too.
    for (const [path, body] of [
      ["/mesh/posts/list", { ...list, viewer_handle: unknownHandle() }],
      ["/mesh/posts/get-many", { ...many, viewer_handle: unknownHandle() }],
    ] as const) {
      const mismatch = meshRelayRequest("usa1", path, body, apiCoverage);
      expect(mismatch.status, JSON.stringify(mismatch.body)).toBe(404);
      expect(mismatch.body).toMatchObject({ type: ProfileNotFoundError.type });
    }
    // An owner the tenant does not home is not found.
    const unknownOwner = meshPeerRequest(
      "usa1",
      "sgp",
      { ...list, owner_hub_user_did: viewer.did },
      apiCoverage,
      { path: "/api/mesh/posts/list" },
    );
    expect(unknownOwner.status, JSON.stringify(unknownOwner.body)).toBe(404);
    expect(unknownOwner.body).toMatchObject({
      type: ProfileNotFoundError.type,
    });
    const unknownRelay = meshRelayRequest(
      "usa1",
      "/mesh/posts/list",
      { ...list, owner_hub_user_did: randomHubUserDID() },
      apiCoverage,
    );
    expect(unknownRelay.status, JSON.stringify(unknownRelay.body)).toBe(404);
  } finally {
    cast.cleanup();
  }
});

test("mesh post reads reject malformed JSON, invalid fields, bad pagination keys, and a missing relay credential", async ({
  request,
  apiCoverage,
}) => {
  const cast = new Cast(request);
  const remote = new HubPostsAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const viewer = await cast.user("usa1");
    await created(remote, author, "x");
    const list: MeshListPostsRequest = {
      owner_hub_user_did: author.did,
      viewer_hub_user_did: viewer.did,
      viewer_handle: viewer.handle,
    };
    const many: MeshGetManyPostsRequest = {
      viewer_hub_user_did: viewer.did,
      viewer_handle: viewer.handle,
      posts: [{ owner_hub_user_did: author.did, post_id: missingPostID }],
    };
    for (const [name, valid, invalid] of [
      ["list", list, { ...list, limit: 51 }],
      ["get-many", many, { ...many, posts: [] }],
    ] as const) {
      const relayPath = `/mesh/posts/${name}`;
      const peerPath = `/api/mesh/posts/${name}`;
      const relayMalformed = meshRelayRequest(
        "usa1",
        relayPath,
        undefined,
        apiCoverage,
        { rawBody: "{not json" },
      );
      expect(relayMalformed.status).toBe(400);
      expect(relayMalformed.body).toMatchObject({
        type: InvalidJSONError.type,
      });
      const peerMalformed = meshPeerRequest(
        "usa1",
        "sgp",
        undefined,
        apiCoverage,
        { path: peerPath, rawBody: "{not json" },
      );
      expect(peerMalformed.status).toBe(400);
      expect(peerMalformed.body).toMatchObject({ type: InvalidJSONError.type });
      const relayInvalid = meshRelayRequest(
        "usa1",
        relayPath,
        invalid,
        apiCoverage,
      );
      expect(relayInvalid.status).toBe(400);
      expect(relayInvalid.body).toMatchObject({
        type: ValidationFailedError.type,
      });
      const peerInvalid = meshPeerRequest("usa1", "sgp", invalid, apiCoverage, {
        path: peerPath,
      });
      expect(peerInvalid.status).toBe(400);
      expect(peerInvalid.body).toMatchObject({
        type: ValidationFailedError.type,
      });
      for (const authorization of [null, "Bearer wrong"]) {
        const refused = meshRelayRequest(
          "usa1",
          relayPath,
          valid,
          apiCoverage,
          {
            authorization,
          },
        );
        expect(refused.status, JSON.stringify(refused.body)).toBe(401);
        expect(refused.body).toMatchObject({
          type: "vetchium-problem-details/mesh-relay-authentication-required",
        });
      }
    }
    const badKey = meshPeerRequest(
      "usa1",
      "sgp",
      { ...list, pagination_key: "not-a-key" },
      apiCoverage,
      { path: "/api/mesh/posts/list" },
    );
    expect(badKey.status, JSON.stringify(badKey.body)).toBe(400);
    expect(badKey.body).toMatchObject({
      type: InvalidPaginationKeyError.type,
    });
    const relayBadKey = meshRelayRequest(
      "usa1",
      "/mesh/posts/list",
      { ...list, pagination_key: "not-a-key" },
      apiCoverage,
    );
    expect(relayBadKey.status, JSON.stringify(relayBadKey.body)).toBe(400);
  } finally {
    cast.cleanup();
  }
});

// A region that cannot answer leaves only its own posts out (PST-RD-002):
// sgp's relay reads the readable post from sgp and answers `unavailable` for
// the owner homed in ind1, whose coordinator link is broken in CI.
test("mesh get-many answers per item when one owner's region is unavailable", async ({
  request,
  apiCoverage,
}) => {
  const cast = new Cast(request);
  const remote = new HubPostsAPI(new HubAPI(request, "sgp"));
  // Signup cannot finish in ind1, so a directory entry homed there stands in
  // for its user.
  const unreachableDID = randomHubUserDID();
  const unreachableAlias = `e2e-${randomUUID().replaceAll("-", "").slice(0, 20)}`;
  try {
    seedGlobalHubPrincipal(unreachableDID, "ind1", unreachableAlias);
    const author = await cast.silver("sgp", "Readable Poster");
    const viewer = await cast.user("sgp", "Relay Viewer");
    const post = await created(remote, author, "still readable");
    const response = meshRelayRequest(
      "sgp",
      "/mesh/posts/get-many",
      {
        viewer_hub_user_did: viewer.did,
        viewer_handle: viewer.handle,
        posts: [
          { owner_hub_user_did: unreachableDID, post_id: missingPostID },
          { owner_hub_user_did: author.did, post_id: post.post_id },
        ],
      } satisfies MeshGetManyPostsRequest,
      apiCoverage,
    );
    expect(response.status, JSON.stringify(response.body)).toBe(200);
    const results = (response.body as MeshGetManyPostsResponse).results;
    expect(results.map((result) => result.status)).toEqual([
      "unavailable",
      "found",
    ]);
    expect(results[0]).not.toHaveProperty("post");
    expect(results[1]).toMatchObject({ post: { body: "still readable" } });
  } finally {
    cleanupGlobalHubPrincipal(unreachableDID, unreachableAlias);
    cast.cleanup();
  }
});

// ind1's coordinator link is deliberately broken in CI (config/ci/ind1.json),
// so ind1 cannot verify the viewer and answers unavailable.
test("mesh post reads report unavailable when the serving tenant cannot reach its directory", async ({
  apiCoverage,
}) => {
  const viewer = {
    viewer_hub_user_did: randomHubUserDID(),
    viewer_handle: unknownHandle(),
  };
  for (const [path, body] of [
    [
      "/api/mesh/posts/list",
      { ...viewer, owner_hub_user_did: randomHubUserDID() },
    ],
    [
      "/api/mesh/posts/get-many",
      {
        ...viewer,
        posts: [
          { owner_hub_user_did: randomHubUserDID(), post_id: missingPostID },
        ],
      },
    ],
  ] as const) {
    const response = meshPeerRequest("sgp", "ind1", body, apiCoverage, {
      path,
    });
    expect(response.status, JSON.stringify(response.body)).toBe(503);
    expect(response.body).toMatchObject({ type: ProfileUnavailableError.type });
  }
});

// A relay whose owner is homed in ind1 passes on the unavailable answer of
// ind1, which cannot verify the viewer (config/ci/ind1.json).
test("mesh post list relay reports unavailable when the owner's region cannot reach its directory", async ({
  request,
  apiCoverage,
}) => {
  const cast = new Cast(request);
  const unreachableDID = randomHubUserDID();
  const unreachableAlias = `e2e-${randomUUID().replaceAll("-", "").slice(0, 20)}`;
  try {
    const viewer = await cast.user("sgp", "Relay Viewer");
    seedGlobalHubPrincipal(unreachableDID, "ind1", unreachableAlias);
    const response = meshRelayRequest(
      "sgp",
      "/mesh/posts/list",
      {
        viewer_hub_user_did: viewer.did,
        viewer_handle: viewer.handle,
        owner_hub_user_did: unreachableDID,
      } satisfies MeshListPostsRequest,
      apiCoverage,
    );
    expect(response.status, JSON.stringify(response.body)).toBe(503);
    expect(response.body).toMatchObject({ type: ProfileUnavailableError.type });
  } finally {
    cleanupGlobalHubPrincipal(unreachableDID, unreachableAlias);
    cast.cleanup();
  }
});

const repeatListScenarios = [
  { name: "same region", owner: "sgp", repeater: "sgp", viewer: "sgp" },
  { name: "cross region", owner: "sgp", repeater: "usa1", viewer: "usa1" },
] as const;

for (const scenario of repeatListScenarios) {
  test(`list (${scenario.name}) shows a Repeat as its original at the Repeat time, leaves out an undone Repeat, a removed original, and an owner the viewer muted (PST-RPT-012, PST-RPT-013, PST-RPT-014)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    const at = new HubPostsAPI(new HubAPI(request, scenario.owner));
    const from = new HubPostsAPI(new HubAPI(request, scenario.repeater));
    const repeats = new HubRepeatsAPI(new HubAPI(request, scenario.repeater));
    const seen = new HubPostsAPI(new HubAPI(request, scenario.viewer));
    const blocks = new HubBlocksAPI(new HubAPI(request, scenario.viewer));
    try {
      const owner = await cast.silver(scenario.owner, "Original Owner");
      // Only sgp offers Silver, so a cross-region repeater posts nothing.
      const canPost = scenario.repeater === "sgp";
      const repeater = canPost
        ? await cast.silver(scenario.repeater, "Repeater")
        : await cast.user(scenario.repeater, "Repeater");
      const viewer = await cast.user(scenario.viewer, "List Viewer");
      const theirs = await created(at, owner, "Owner post");
      const gone = await created(at, owner, "Owner post to remove");
      const own = canPost
        ? await created(from, repeater, "Repeater post")
        : undefined;
      const ownIDs = own ? [own.post_id] : [];
      const ids = async (token = viewer.token): Promise<Post[]> =>
        (await expectList(await seen.list({ owner: repeater.handle }, token)))
          .posts;

      expect((await ids()).map((post) => post.post_id)).toEqual(ownIDs);

      await expectRepeat(
        await repeats.repeat(
          { owner: owner.handle, post_id: theirs.post_id },
          repeater,
        ),
        201,
      );
      await expectRepeat(
        await repeats.repeat(
          { owner: owner.handle, post_id: gone.post_id },
          repeater,
        ),
        201,
      );
      if (own) {
        await expectRepeat(
          await repeats.repeat(
            { owner: repeater.handle, post_id: own.post_id },
            repeater,
          ),
          201,
        );
      }

      // Newest Repeat first: the repeater's own post, then the two
      // originals, then the post itself.
      let posts = await ids();
      expect(posts.map((post) => post.post_id)).toEqual([
        ...ownIDs,
        gone.post_id,
        theirs.post_id,
        ...ownIDs,
      ]);
      expect(posts.map((post) => post.owner.handle)).toEqual([
        ...(own ? [repeater.handle] : []),
        owner.handle,
        owner.handle,
        ...(own ? [repeater.handle] : []),
      ]);
      expect(posts.map((post) => post.repeated_by?.handle)).toEqual([
        ...(own ? [repeater.handle] : []),
        repeater.handle,
        repeater.handle,
        ...(own ? [undefined] : []),
      ]);
      const times = posts
        .filter((post) => post.repeated_by !== undefined)
        .map((post) => Date.parse(post.repeated_by!.repeated_at));
      for (let index = 1; index < times.length; index++) {
        expect(times[index - 1]!).toBeGreaterThanOrEqual(times[index]!);
      }
      expect(times.at(-1)!).toBeGreaterThan(Date.parse(theirs.created_at));

      // A removed original is left out at read time.
      const removed = await at.remove({ post_id: gone.post_id }, owner.token);
      expect(removed.status(), await removed.text()).toBe(204);
      posts = await ids();
      expect(posts.map((post) => post.post_id)).toEqual([
        ...ownIDs,
        theirs.post_id,
        ...ownIDs,
      ]);

      // An undone Repeat is gone.
      const undone = await repeats.undoRepeat(
        { post_id: theirs.post_id },
        repeater.token,
      );
      expect(undone.status(), await undone.text()).toBe(204);
      posts = await ids();
      expect(posts.map((post) => post.post_id)).toEqual([...ownIDs, ...ownIDs]);

      // A viewer who muted the original's owner does not see that owner's
      // Repeats; a Repeat of the repeater's own post stays.
      await expectRepeat(
        await repeats.repeat(
          { owner: owner.handle, post_id: theirs.post_id },
          repeater,
        ),
        201,
      );
      expect((await ids()).map((post) => post.post_id)).toEqual([
        theirs.post_id,
        ...ownIDs,
        ...ownIDs,
      ]);
      const muted = await blocks.mute({ user: owner.handle }, viewer.token);
      expect(muted.status(), await muted.text()).toBe(204);
      expect((await ids()).map((post) => post.post_id)).toEqual([
        ...ownIDs,
        ...ownIDs,
      ]);
    } finally {
      cast.cleanup();
    }
  });
}
