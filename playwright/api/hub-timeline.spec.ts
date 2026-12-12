import type { Post } from "typespec/hub/posts/posts";
import { InvalidPaginationKeyError } from "typespec/problem/common";
import {
  InvalidJSONError,
  ValidationFailedError,
} from "typespec/problem/details";
import { AuthenticationRequiredError } from "typespec/problem/hub/authentication";
import { insertHubPosts, type TestTenant } from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI } from "../lib/hub-api.ts";
import { setHubHome } from "../lib/hub-applicant.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import { followSettled, HubFollowsAPI } from "../lib/hub-follows.ts";
import {
  Cast,
  expectList,
  expectNoContent,
  expectPost,
  expectProblem,
  expectRepeat,
  expectTimeline,
  HubPostsAPI,
  HubQuotesAPI,
  HubRepeatsAPI,
  type PostUser,
} from "../lib/hub-posts.ts";

interface Scenario {
  name: string;
  followee: TestTenant;
  follower: TestTenant;
}

const scenarios: Scenario[] = [
  { name: "same region", followee: "sgp", follower: "sgp" },
  { name: "cross region", followee: "sgp", follower: "usa1" },
];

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
    quotes: new HubQuotesAPI(hub),
    repeats: new HubRepeatsAPI(hub),
  };
}

type Apis = ReturnType<typeof apis>;

/**
 * A Silver author `a`, a reader `b`, and a third Silver author `c` whom the
 * reader never follows. `b` posts only where the region offers Silver; every
 * reader can quote, so `own` gives `b` an entry in any region.
 */
interface World {
  a: PostUser;
  b: PostUser;
  c: PostUser;
  canPost: boolean;
  at: Apis;
  from: Apis;
}

async function world(
  cast: Cast,
  request: ConstructorParameters<typeof Cast>[0],
  scenario: Scenario,
): Promise<World> {
  const canPost = scenario.follower === "sgp";
  return {
    a: await cast.silver(scenario.followee, "Timeline Author"),
    b: canPost
      ? await cast.silver(scenario.follower, "Timeline Reader")
      : await cast.user(scenario.follower, "Timeline Reader"),
    c: await cast.silver(scenario.followee, "Unfollowed Author"),
    canPost,
    at: apis(request, scenario.followee),
    from: apis(request, scenario.follower),
  };
}

async function say(api: Apis, user: PostUser, body: string): Promise<Post> {
  return expectPost(await api.posts.create({ body }, user), 201);
}

/** The reader's own entry: a quote of a post by `c`, whom `b` does not follow. */
async function ownEntry(w: World, body: string): Promise<Post> {
  const target = await say(w.at, w.c, `Source of ${body}`);
  return expectPost(
    await w.from.quotes.create(
      {
        target: {
          type: "timeline_post",
          owner: w.c.handle,
          post_id: target.post_id,
        },
        body,
      },
      w.b,
    ),
    201,
  );
}

async function followed(
  cast: Cast,
  w: World,
  who: PostUser = w.b,
  whom: PostUser = w.a,
): Promise<void> {
  await followSettled(
    who === w.b ? w.from.follows : w.at.follows,
    who.token,
    whom.handle,
    cast.key(who),
  );
}

/** The post IDs of the reader's first Timeline page, newest first. */
async function ids(api: Apis, user: PostUser, limit = 50): Promise<string[]> {
  const page = await expectTimeline(
    await api.posts.timeline({ limit }, user.token),
  );
  return page.posts.map((post) => post.post_id);
}

for (const scenario of scenarios) {
  test(`timeline (${scenario.name}) holds a new user's own posts and quotes newest first and is empty for a user with none`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      const free = await cast.user(scenario.follower, "Free Reader");

      // Nothing yet: an empty list, not a null.
      const empty = await expectTimeline(
        await w.from.posts.timeline({}, free.token),
      );
      expect(empty).toEqual({ posts: [], following_count: 0 });

      const theirs = await say(w.at, w.a, "Not on b's Timeline");
      const first = w.canPost
        ? await say(w.from, w.b, "First")
        : await ownEntry(w, "First");
      const second = await ownEntry(w, "Second");
      const quote = await expectPost(
        await w.from.quotes.create(
          {
            target: {
              type: "timeline_post",
              owner: w.a.handle,
              post_id: theirs.post_id,
            },
            body: "Worth reading",
          },
          w.b,
        ),
        201,
      );

      const page = await expectTimeline(
        await w.from.posts.timeline({}, w.b.token),
      );
      expect(page.posts.map((post) => post.post_id)).toEqual([
        quote.post_id,
        second.post_id,
        first.post_id,
      ]);
      expect(page.posts.map((post) => post.kind)).toEqual([
        "quote",
        "quote",
        w.canPost ? "post" : "quote",
      ]);
      expect(page.posts[0]!.embed?.state).toBe("post");
      expect(page.posts.every((post) => post.owner.handle === w.b.handle)).toBe(
        true,
      );
      expect(page.posts.every((post) => post.blocked_by_owner === false)).toBe(
        true,
      );
      expect(page.following_count).toBe(0);
      expect(page.next_pagination_key).toBeUndefined();

      // The author's own Timeline holds only the author's post.
      expect(await ids(w.at, w.a)).toEqual([theirs.post_id]);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) backfills a follow and shows the followee's next post after fan-out`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      const a1 = await say(w.at, w.a, "A one");
      const a2 = await say(w.at, w.a, "A two");
      const own = await ownEntry(w, "B own");
      const a3 = await say(w.at, w.a, "A three");

      await followed(cast, w);
      const page = await expectTimeline(
        await w.from.posts.timeline({}, w.b.token),
      );
      // The backfill and the own post interleave by creation time.
      expect(page.posts.map((post) => post.post_id)).toEqual([
        a3.post_id,
        own.post_id,
        a2.post_id,
        a1.post_id,
      ]);
      expect(page.posts[0]!.owner.handle).toBe(w.a.handle);
      expect(page.following_count).toBe(1);

      // A post written after the follow arrives by event, not by the read.
      const a4 = await say(w.at, w.a, "A four");
      await expect
        .poll(() => ids(w.from, w.b), { timeout: 30_000, intervals: [500] })
        .toEqual([a4.post_id, a3.post_id, own.post_id, a2.post_id, a1.post_id]);

      // A quote of the followee also reaches the follower's Timeline.
      const quote = await expectPost(
        await w.at.quotes.create(
          {
            target: {
              type: "timeline_post",
              owner: w.b.handle,
              post_id: own.post_id,
            },
            body: "Quoting b",
          },
          w.a,
        ),
        201,
      );
      await expect
        .poll(async () => (await ids(w.from, w.b))[0], {
          timeout: 30_000,
          intervals: [500],
        })
        .toBe(quote.post_id);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) drops the followee's posts on unfollow and restores them on a refollow`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      const a1 = await say(w.at, w.a, "A one");
      const own = await ownEntry(w, "B own");
      await followed(cast, w);
      expect(await ids(w.from, w.b)).toEqual([own.post_id, a1.post_id]);

      await expectNoContent(
        await w.from.follows.unfollow({ user: w.a.handle }, w.b.token),
      );
      const page = await expectTimeline(
        await w.from.posts.timeline({}, w.b.token),
      );
      expect(page.posts.map((post) => post.post_id)).toEqual([own.post_id]);
      expect(page.following_count).toBe(0);

      // A post written while unfollowed never reaches the Timeline, and a
      // refollow backfills the latest posts again.
      const a2 = await say(w.at, w.a, "A two");
      await followed(cast, w);
      expect(await ids(w.from, w.b)).toEqual([
        a2.post_id,
        own.post_id,
        a1.post_id,
      ]);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) drops the followee's posts when the reader blocks them`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      await say(w.at, w.a, "A one");
      const own = await ownEntry(w, "B own");
      // The marker author shares the followee's region and fan-out job, so a
      // marker post that arrives proves the job passed the earlier post.
      const marker = await cast.silver(scenario.followee, "Marker Author");
      await followed(cast, w);
      await followed(cast, w, w.b, marker);
      expect(await ids(w.from, w.b)).toHaveLength(2);

      await expectNoContent(
        await w.from.blocks.block({ user: w.a.handle }, w.b.token),
      );
      expect(await ids(w.from, w.b)).toEqual([own.post_id]);
      // The block ended the follow, so a new post stays away.
      const missed = await say(w.at, w.a, "A two");
      const later = await say(w.at, marker, "Marker post");
      await expectNoContent(
        await w.from.blocks.unblock({ user: w.a.handle }, w.b.token),
      );
      await expect
        .poll(() => ids(w.from, w.b), { timeout: 30_000, intervals: [500] })
        .toContain(later.post_id);
      expect(await ids(w.from, w.b)).not.toContain(missed.post_id);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) drops the followee's posts when the followee blocks the reader`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      await say(w.at, w.a, "A one");
      const own = await ownEntry(w, "B own");
      await followed(cast, w);
      expect(await ids(w.from, w.b)).toHaveLength(2);

      await expectNoContent(
        await w.at.blocks.block({ user: w.b.handle }, w.a.token),
      );
      // The block notice reaches the reader's tenant by event.
      await expect
        .poll(() => ids(w.from, w.b), { timeout: 30_000, intervals: [500] })
        .toEqual([own.post_id]);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) drops the followee's posts when the reader mutes them`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      await say(w.at, w.a, "A one");
      const own = await ownEntry(w, "B own");
      await followed(cast, w);
      expect(await ids(w.from, w.b)).toHaveLength(2);

      await expectNoContent(
        await w.from.blocks.mute({ user: w.a.handle }, w.b.token),
      );
      expect(await ids(w.from, w.b)).toEqual([own.post_id]);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) leaves a removed post out`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      const a1 = await say(w.at, w.a, "A one");
      const a2 = await say(w.at, w.a, "A two");
      const own = await ownEntry(w, "B own");
      await followed(cast, w);
      expect(await ids(w.from, w.b)).toEqual([
        own.post_id,
        a2.post_id,
        a1.post_id,
      ]);

      await expectNoContent(
        await w.at.posts.remove({ post_id: a2.post_id }, w.a.token),
      );
      expect(await ids(w.from, w.b)).toEqual([own.post_id, a1.post_id]);
      await expectNoContent(
        await w.from.posts.remove({ post_id: own.post_id }, w.b.token),
      );
      expect(await ids(w.from, w.b)).toEqual([a1.post_id]);
    } finally {
      cast.cleanup();
    }
  });

  // Another region can fail alone; in one region the reader's tenant fails
  // with the author's.
  if (scenario.followee !== scenario.follower) {
    test(`timeline (${scenario.name}) leaves out the posts of a region that does not answer and shows them again when it returns`, async ({
      request,
    }) => {
      const cast = new Cast(request);
      let author: PostUser | undefined;
      try {
        const w = await world(cast, request, scenario);
        author = w.a;
        const a1 = await say(w.at, w.a, "A one");
        const own = await ownEntry(w, "B own");
        await followed(cast, w);
        expect(await ids(w.from, w.b)).toEqual([own.post_id, a1.post_id]);

        setHubHome(w.a.did, "gone");
        try {
          // No error and no notice: the reader sees what is reachable.
          const page = await expectTimeline(
            await w.from.posts.timeline({}, w.b.token),
          );
          expect(page.posts.map((post) => post.post_id)).toEqual([own.post_id]);
          expect(page.following_count).toBe(1);
        } finally {
          setHubHome(w.a.did, w.a.tenant);
        }
        await expect
          .poll(() => ids(w.from, w.b), { timeout: 30_000, intervals: [500] })
          .toEqual([own.post_id, a1.post_id]);
      } finally {
        if (author !== undefined) setHubHome(author.did, author.tenant);
        cast.cleanup();
      }
    });
  }

  test(`timeline (${scenario.name}) pages with a limit, keeps the key moving past a removed post, and ends only without a key`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      const made: Post[] = [];
      for (const body of ["One", "Two", "Three", "Four", "Five"]) {
        made.push(await ownEntry(w, body));
      }
      const [p1, p2, p3, p4, p5] = made as [Post, Post, Post, Post, Post];
      await followed(cast, w);

      const first = await expectTimeline(
        await w.from.posts.timeline({ limit: 2 }, w.b.token),
      );
      expect(first.posts.map((post) => post.post_id)).toEqual([
        p5.post_id,
        p4.post_id,
      ]);
      expect(first.following_count).toBe(1);
      expect(first.next_pagination_key).toBeDefined();

      // A removed post leaves a short page, and the key still advances.
      await expectNoContent(
        await w.from.posts.remove({ post_id: p3.post_id }, w.b.token),
      );
      const second = await expectTimeline(
        await w.from.posts.timeline(
          { limit: 2, pagination_key: first.next_pagination_key! },
          w.b.token,
        ),
      );
      expect(second.posts.map((post) => post.post_id)).toEqual([p2.post_id]);
      expect(second.next_pagination_key).toBeDefined();

      const last = await expectTimeline(
        await w.from.posts.timeline(
          { limit: 2, pagination_key: second.next_pagination_key! },
          w.b.token,
        ),
      );
      expect(last.posts.map((post) => post.post_id)).toEqual([p1.post_id]);
      expect(last.next_pagination_key).toBeUndefined();
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) refuses bad bodies, a missing session, and keys of another reader or list`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await world(cast, request, scenario);
      const other = await cast.user(scenario.follower, "Other Reader");
      await ownEntry(w, "One");
      await ownEntry(w, "Two");
      const api = w.from.posts;

      for (const limit of [0, 51]) {
        const response = await api.timeline({ limit }, w.b.token);
        await expectProblem(response, 400, ValidationFailedError.type);
        expect((await response.json()).fields).toEqual(["limit"]);
      }
      const empty = await api.timeline({ pagination_key: "" }, w.b.token);
      await expectProblem(empty, 400, ValidationFailedError.type);
      expect((await empty.json()).fields).toEqual(["pagination_key"]);
      await expectProblem(
        await api.rawJSON("/timeline/list", "{", w.b.token),
        400,
        InvalidJSONError.type,
      );
      await expectProblem(
        await api.raw("/timeline/list", {}),
        401,
        AuthenticationRequiredError.type,
      );

      await expectProblem(
        await api.timeline({ pagination_key: "not-a-key" }, w.b.token),
        400,
        InvalidPaginationKeyError.type,
      );
      const page = await expectTimeline(
        await api.timeline({ limit: 1 }, w.b.token),
      );
      const key = page.next_pagination_key!;
      await expectProblem(
        await api.timeline({ pagination_key: key }, other.token),
        400,
        InvalidPaginationKeyError.type,
      );
      await expectProblem(
        await api.timeline({ pagination_key: `${key}x` }, w.b.token),
        400,
        InvalidPaginationKeyError.type,
      );
      // A key of another list does not page the Timeline.
      const own = await expectList(
        await api.list({ owner: w.b.handle, limit: 1 }, w.b.token),
      );
      await expectProblem(
        await api.timeline(
          { pagination_key: own.next_pagination_key! },
          w.b.token,
        ),
        400,
        InvalidPaginationKeyError.type,
      );
    } finally {
      cast.cleanup();
    }
  });
}

/**
 * A Silver original owner `o`, two repeaters `p1` and `p2` (Repeats need no
 * plan, so they are free users), and a reader. The owner and the repeaters
 * share the followee's region, so each Repeat is delivered to the reader's
 * region in the cross-region scenario.
 */
interface RepeatWorld {
  o: PostUser;
  p1: PostUser;
  p2: PostUser;
  reader: PostUser;
  at: Apis;
  from: Apis;
}

async function repeatWorld(
  cast: Cast,
  request: ConstructorParameters<typeof Cast>[0],
  scenario: Scenario,
): Promise<RepeatWorld> {
  return {
    o: await cast.silver(scenario.followee, "Original Owner"),
    p1: await cast.user(scenario.followee, "First Repeater"),
    p2: await cast.user(scenario.followee, "Second Repeater"),
    reader: await cast.user(scenario.follower, "Repeat Reader"),
    at: apis(request, scenario.followee),
    from: apis(request, scenario.follower),
  };
}

function apiOf(w: RepeatWorld, user: PostUser): Apis {
  return user.tenant === w.reader.tenant ? w.from : w.at;
}

async function follow(
  cast: Cast,
  w: RepeatWorld,
  who: PostUser,
  whom: PostUser,
): Promise<void> {
  await followSettled(
    apiOf(w, who).follows,
    who.token,
    whom.handle,
    cast.key(who),
  );
}

async function repeat(
  w: RepeatWorld,
  by: PostUser,
  post: Post,
): Promise<string> {
  const response = await expectRepeat(
    await w.at.repeats.repeat({ owner: w.o.handle, post_id: post.post_id }, by),
    201,
  );
  return response.repeat_post_id;
}

/** A quote of `post` by `by`. Its arrival at a reader shows the fan-out job
 * passed the Repeats `by` made earlier, which it claims oldest first. */
async function marker(w: RepeatWorld, by: PostUser, post: Post): Promise<Post> {
  return expectPost(
    await w.at.quotes.create(
      {
        target: {
          type: "timeline_post",
          owner: w.o.handle,
          post_id: post.post_id,
        },
        body: "Marker",
      },
      by,
    ),
    201,
  );
}

async function page(api: Apis, user: PostUser): Promise<Post[]> {
  return (
    await expectTimeline(await api.posts.timeline({ limit: 50 }, user.token))
  ).posts;
}

async function awaitIds(
  api: Apis,
  user: PostUser,
  want: string[],
): Promise<void> {
  await expect
    .poll(() => ids(api, user), { timeout: 30_000, intervals: [500] })
    .toEqual(want);
}

for (const scenario of scenarios) {
  test(`timeline (${scenario.name}) delivers a Repeat to a follower of the repeater only, with repeated_by at the Repeat time, and keeps the first repeater (PST-RPT-009, PST-RPT-010, PST-RPT-013)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await repeatWorld(cast, request, scenario);
      const post = await say(w.at, w.o, "Original");
      await follow(cast, w, w.reader, w.p1);
      await follow(cast, w, w.reader, w.p2);
      expect(await ids(w.from, w.reader)).toEqual([]);

      await repeat(w, w.p1, post);
      await awaitIds(w.from, w.reader, [post.post_id]);
      const [item] = await page(w.from, w.reader);
      expect(item!.owner.handle).toBe(w.o.handle);
      expect(item!.blocked_by_owner).toBe(false);
      expect(item!.repeated_by?.handle).toBe(w.p1.handle);
      // repeated_at is the Repeat's creation time, which the repeater's
      // Posts list shows too.
      const listed = await expectList(
        await w.at.posts.list({ owner: w.p1.handle }, w.p1.token),
      );
      expect(listed.posts[0]!.repeated_by?.repeated_at).toBe(
        item!.repeated_by!.repeated_at,
      );
      expect(Date.parse(item!.repeated_by!.repeated_at)).toBeGreaterThan(
        Date.parse(post.created_at),
      );

      // A later Repeat of the same post by another followee changes nothing,
      // and a quote of the seen post is a new item.
      await repeat(w, w.p2, post);
      const quote = await marker(w, w.p1, post);
      await awaitIds(w.from, w.reader, [quote.post_id, post.post_id]);
      const items = await page(w.from, w.reader);
      expect(items[0]!.kind).toBe("quote");
      expect(items[0]!.repeated_by).toBeUndefined();
      expect(items[1]!.repeated_by?.handle).toBe(w.p1.handle);
      expect(items[1]!.repeated_by?.repeated_at).toBe(
        item!.repeated_by!.repeated_at,
      );

      // The repeater's undo leaves the delivered item (PST-RPT-009).
      const response = await w.at.repeats.undoRepeat(
        { post_id: post.post_id },
        w.p1.token,
      );
      await expectNoContent(response);
      expect(await ids(w.from, w.reader)).toEqual([
        quote.post_id,
        post.post_id,
      ]);

      // A removed original drops out at read time (PST-RPT-012).
      await expectNoContent(
        await w.at.posts.remove({ post_id: post.post_id }, w.o.token),
      );
      expect(await ids(w.from, w.reader)).toEqual([quote.post_id]);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) counts a post the reader already holds as seen, and skips the original owner and the repeater (PST-RPT-010, PST-RPT-011)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await repeatWorld(cast, request, scenario);
      const post = await say(w.at, w.o, "Original");
      // The reader follows the owner first, so the backfill holds the post.
      await follow(cast, w, w.reader, w.o);
      await follow(cast, w, w.reader, w.p1);
      await follow(cast, w, w.o, w.p1);

      await repeat(w, w.p1, post);
      const quote = await marker(w, w.p1, post);
      await awaitIds(w.from, w.reader, [quote.post_id, post.post_id]);
      const items = await page(w.from, w.reader);
      expect(items[1]!.repeated_by).toBeUndefined();

      // The original owner follows the repeater and gets the quote, but the
      // Repeat adds no entry: their own post shows once, without repeated_by.
      await awaitIds(w.at, w.o, [quote.post_id, post.post_id]);
      expect((await page(w.at, w.o))[1]!.repeated_by).toBeUndefined();

      // The repeater's own Timeline holds no entry for the Repeat.
      expect(await ids(w.at, w.p1)).toEqual([quote.post_id]);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) leaves out a Repeat of an owner the reader muted or blocked, and hides one delivered before a mute (PST-RPT-010, PST-RPT-013)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await repeatWorld(cast, request, scenario);
      const muter = await cast.user(scenario.follower, "Muter");
      const blocker = await cast.user(scenario.follower, "Blocker");
      const post = await say(w.at, w.o, "Original");
      for (const reader of [w.reader, muter, blocker]) {
        await follow(cast, w, reader, w.p1);
      }
      await expectNoContent(
        await w.from.blocks.mute({ user: w.o.handle }, muter.token),
      );
      await expectNoContent(
        await w.from.blocks.block({ user: w.o.handle }, blocker.token),
      );

      await repeat(w, w.p1, post);
      const quote = await marker(w, w.p1, post);
      // The marker arrives, and the Repeat does not.
      await awaitIds(w.from, w.reader, [quote.post_id, post.post_id]);
      await awaitIds(w.from, muter, [quote.post_id]);
      await awaitIds(w.from, blocker, [quote.post_id]);

      // A mute after delivery hides the item at read time.
      await expectNoContent(
        await w.from.blocks.mute({ user: w.o.handle }, w.reader.token),
      );
      expect(await ids(w.from, w.reader)).toEqual([quote.post_id]);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) leaves out a Repeat of an owner who blocked the reader, at fan-out and at read time (PST-RPT-010, PST-RPT-013)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await repeatWorld(cast, request, scenario);
      const second = await cast.user(scenario.follower, "Second Reader");
      const first = await say(w.at, w.o, "Original one");
      // The second reader follows the owner too, so the block notice must
      // end that follow before the next Repeat: it shows the notice arrived.
      await follow(cast, w, w.reader, w.p1);
      await follow(cast, w, second, w.p1);
      await follow(cast, w, second, w.o);

      await repeat(w, w.p1, first);
      const marker1 = await marker(w, w.p1, first);
      await awaitIds(w.from, w.reader, [marker1.post_id, first.post_id]);
      await awaitIds(w.from, second, [marker1.post_id, first.post_id]);

      // A block after delivery hides the delivered Repeat at read time.
      await expectNoContent(
        await w.at.blocks.block({ user: w.reader.handle }, w.o.token),
      );
      await expectNoContent(
        await w.at.blocks.block({ user: second.handle }, w.o.token),
      );
      await awaitIds(w.from, w.reader, [marker1.post_id]);
      await awaitIds(w.from, second, [marker1.post_id]);

      // A Repeat made after the block is not delivered.
      const next = await say(w.at, w.o, "Original two");
      await repeat(w, w.p1, next);
      const marker2 = await marker(w, w.p1, next);
      await awaitIds(w.from, w.reader, [marker2.post_id, marker1.post_id]);
      await awaitIds(w.from, second, [marker2.post_id, marker1.post_id]);
    } finally {
      cast.cleanup();
    }
  });

  test(`timeline (${scenario.name}) deletes a repeat entry when the reader unfollows the repeater, and keeps a third user's repeat entry when the reader unfollows the owner (PST-TL-007)`, async ({
    request,
  }) => {
    const cast = new Cast(request);
    try {
      const w = await repeatWorld(cast, request, scenario);
      const post = await say(w.at, w.o, "Original");
      await follow(cast, w, w.reader, w.p1);
      await repeat(w, w.p1, post);
      await awaitIds(w.from, w.reader, [post.post_id]);
      await expectNoContent(
        await w.from.follows.unfollow({ user: w.p1.handle }, w.reader.token),
      );
      expect(await ids(w.from, w.reader)).toEqual([]);

      // The owner's newer posts push the original out of the backfill, which
      // takes the latest 20, so the reader holds it only as a repeat entry.
      const other = await cast.user(scenario.follower, "Other Reader");
      const old = await say(w.at, w.o, "Old original");
      insertHubPosts(w.o.did, w.o.tenant, 22);
      await follow(cast, w, other, w.p1);
      await repeat(w, w.p1, old);
      await awaitIds(w.from, other, [old.post_id]);
      await follow(cast, w, other, w.o);
      expect(await ids(w.from, other)).toContain(old.post_id);
      await expectNoContent(
        await w.from.follows.unfollow({ user: w.o.handle }, other.token),
      );
      await awaitIds(w.from, other, [old.post_id]);
      expect((await page(w.from, other))[0]!.repeated_by?.handle).toBe(
        w.p1.handle,
      );
    } finally {
      cast.cleanup();
    }
  });
}
