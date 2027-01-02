import { randomUUID } from "node:crypto";
import type { APIRequestContext } from "@playwright/test";
import type {
  MeshArticle,
  MeshGetArticleRequest,
} from "typespec/hub/articles/mesh";
import type { PostID } from "typespec/hub/posts/posts";
import {
  IdempotencyKeyConflictError,
  InvalidPaginationKeyError,
} from "typespec/problem/common";
import {
  InvalidJSONError,
  ValidationFailedError,
} from "typespec/problem/details";
import {
  HubArticleConflictError,
  HubArticleIncompleteErrorType,
  HubArticleLimitReachedError,
  HubArticleNotFoundError,
  HubArticleSlugTakenError,
} from "typespec/problem/hub/articles";
import { AuthenticationRequiredError } from "typespec/problem/hub/authentication";
import {
  HubPostLimitReachedError,
  HubPostNotFoundError,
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
  insertHubArticleDrafts,
  insertHubPosts,
  seedGlobalHubPrincipal,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { setHubHome } from "../lib/hub-applicant.ts";
import {
  type ArticleOperation,
  expectArticle,
  expectArticleList,
  expectMyArticle,
  expectStatus,
  expectVersion,
  expectVersionList,
  HubArticlesAPI,
  publishArticle,
} from "../lib/hub-articles.ts";
import { followSettled, HubFollowsAPI } from "../lib/hub-follows.ts";
import {
  Cast,
  expectList,
  expectNoContent,
  expectPost,
  expectProblem,
  expectQuotes,
  expectReplies,
  expectTimeline,
  HubPostsAPI,
  HubQuotesAPI,
  HubRepeatsAPI,
  HubRepliesAPI,
  type PostUser,
} from "../lib/hub-posts.ts";
import { meshPeerRequest, meshRelayRequest } from "../lib/mesh.ts";
import { makePNG } from "../lib/profile-picture-fixture.ts";

const ownOperations: ArticleOperation[] = [
  "/articles/autosave",
  "/articles/save-version",
  "/articles/set-slug",
  "/articles/publish",
  "/articles/unpublish",
  "/articles/delete",
  "/articles/get-mine",
  "/articles/list-versions",
  "/articles/get-version",
];

const bodyOperations: ArticleOperation[] = [
  ...ownOperations,
  "/articles/create",
  "/articles/list-mine",
  "/articles/get",
];

const missingID = "0".repeat(20) + "a".repeat(20);

function randomHubUserDID(): string {
  return `018f7e32-7b5a-7d31-8fd0-${randomUUID().replaceAll("-", "").slice(0, 12)}`;
}

function apis(request: APIRequestContext, tenant: "sgp" | "usa1") {
  const hub = new HubAPI(request, tenant);
  return {
    articles: new HubArticlesAPI(hub),
    posts: new HubPostsAPI(hub),
    replies: new HubRepliesAPI(hub),
    quotes: new HubQuotesAPI(hub),
    repeats: new HubRepeatsAPI(hub),
    follows: new HubFollowsAPI(hub),
  };
}

/** A body for each own operation that names `articleID`. */
function ownRequest(
  operation: ArticleOperation,
  articleID: string,
): Record<string, unknown> {
  const named = { article_id: articleID };
  switch (operation) {
    case "/articles/autosave":
      return { ...named, revision: 1, title: "t", body: "b" };
    case "/articles/save-version":
    case "/articles/publish":
      return { ...named, revision: 1 };
    case "/articles/set-slug":
      return { ...named, slug: `slug-${randomUUID()}` };
    case "/articles/get-version":
      return { ...named, version: 1 };
    default:
      return named;
  }
}

test("an Article goes from draft to published, unpublished, and published again, and no reader sees autosaved text", async ({
  request,
}) => {
  const cast = new Cast(request);
  const sgp = apis(request, "sgp");
  const usa = apis(request, "usa1");
  try {
    const author = await cast.silver("sgp", "Writer");
    const reader = await cast.user("usa1", "Reader");

    const key = cast.key(author);
    const draft = await expectMyArticle(
      await sgp.articles.create({ title: "  A title " }, author, key),
      201,
    );
    const replay = await expectMyArticle(
      await sgp.articles.create({ title: "  A title " }, author, key),
      201,
    );
    expect(replay.article_id).toBe(draft.article_id);
    expect(draft).toMatchObject({
      state: "draft",
      title: "A title",
      body: "",
      revision: 1,
      latest_version: 0,
      has_unsaved_changes: true,
      images: [],
    });
    await expectProblem(
      await sgp.articles.create({ title: "Another" }, author, key),
      409,
      IdempotencyKeyConflictError.type,
    );

    const id = draft.article_id;
    const saved = await expectStatus(
      await sgp.articles.autosave(
        {
          article_id: id,
          revision: 1,
          title: "A title",
          body: "The first words.",
          tags: ["golang"],
        },
        author.token,
      ),
    );
    expect(saved).toMatchObject({ revision: 2, latest_version: 0 });
    const mine = await expectMyArticle(
      await sgp.articles.getMine({ article_id: id }, author.token),
    );
    expect(mine).toMatchObject({
      body: "The first words.",
      tags: ["golang"],
    });

    const versionKey = cast.key(author);
    const versioned = await expectStatus(
      await sgp.articles.saveVersion(
        { article_id: id, revision: 2 },
        author,
        versionKey,
      ),
    );
    expect(versioned).toMatchObject({
      latest_version: 1,
      has_unsaved_changes: false,
    });
    expect(
      await expectStatus(
        await sgp.articles.saveVersion(
          { article_id: id, revision: 2 },
          author,
          versionKey,
        ),
      ),
    ).toMatchObject({ latest_version: 1 });
    await expectProblem(
      await sgp.articles.saveVersion(
        { article_id: id, revision: 9 },
        author,
        versionKey,
      ),
      409,
      IdempotencyKeyConflictError.type,
    );
    const versions = await expectVersionList(
      await sgp.articles.listVersions({ article_id: id }, author.token),
    );
    expect(versions.versions.map((v) => v.version)).toEqual([1]);

    const slug = `slug-${randomUUID()}`;
    await expectStatus(
      await sgp.articles.setSlug({ article_id: id, slug }, author.token),
    );
    const reading = { owner: author.handle, slug };
    await expectProblem(
      await usa.articles.get(reading, reader.token),
      404,
      HubPostNotFoundError.type,
    );

    const published = await expectStatus(
      await sgp.articles.publish(
        { article_id: id, revision: versioned.revision },
        author.token,
      ),
    );
    expect(published).toMatchObject({ state: "published", latest_version: 1 });
    expect(published.first_published_at).toBeDefined();

    for (const [api, token] of [
      [sgp.articles, author.token],
      [usa.articles, reader.token],
    ] as const) {
      const article = await expectArticle(await api.get(reading, token));
      expect(article.body).toBe("The first words.");
      expect(article.post).toMatchObject({
        post_id: id,
        kind: "article",
        tags: ["golang"],
        article: { slug, title: "A title", excerpt: "The first words." },
      });
      expect(article.post.body).toBeUndefined();
    }

    // Autosaved text stays private until a version is saved.
    const autosaved = await expectStatus(
      await sgp.articles.autosave(
        {
          article_id: id,
          revision: published.revision,
          title: "A new title",
          body: "Private words.",
        },
        author.token,
      ),
    );
    expect(
      (await expectArticle(await usa.articles.get(reading, reader.token))).body,
    ).toBe("The first words.");
    await expectStatus(
      await sgp.articles.saveVersion(
        { article_id: id, revision: autosaved.revision },
        author,
      ),
    );
    const updated = await expectArticle(
      await usa.articles.get(reading, reader.token),
    );
    expect(updated.body).toBe("Private words.");
    expect(updated.post).toMatchObject({
      edited: true,
      article: { title: "A new title" },
    });

    await expectNoContent(
      await sgp.articles.unpublish({ article_id: id }, author.token),
    );
    await expectProblem(
      await sgp.articles.unpublish({ article_id: id }, author.token),
      404,
      HubArticleNotFoundError.type,
    );
    for (const [api, token] of [
      [sgp.articles, author.token],
      [usa.articles, reader.token],
    ] as const) {
      await expectProblem(
        await api.get(reading, token),
        404,
        HubPostNotFoundError.type,
      );
    }
    await expectStatus(
      await sgp.articles.publish(
        { article_id: id, revision: autosaved.revision },
        author.token,
      ),
    );
    await expectArticle(await usa.articles.get(reading, reader.token));

    for (const action of [
      "hub.article.created",
      "hub.article.autosaved",
      "hub.article.version-saved",
      "hub.article.published",
      "hub.article.unpublished",
    ]) {
      const events = hubAuditEventsForActor(author.did, action);
      expect(events.length, action).toBeGreaterThan(0);
      expect(JSON.stringify(events), action).not.toContain("words");
      expect(JSON.stringify(events), action).not.toContain(slug);
    }

    await expectNoContent(
      await sgp.articles.remove({ article_id: id }, author.token),
    );
    await expectProblem(
      await sgp.articles.getMine({ article_id: id }, author.token),
      404,
      HubArticleNotFoundError.type,
    );
    await expectProblem(
      await usa.articles.get(reading, reader.token),
      404,
      HubPostNotFoundError.type,
    );
  } finally {
    cast.cleanup();
  }
});

test("every Article operation refuses a missing session, malformed JSON, and invalid fields", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = apis(request, "sgp").articles;
  try {
    const author = await cast.silver("sgp");
    for (const token of [undefined, "not-a-session"]) {
      for (const operation of [
        ...bodyOperations,
        "/articles/count-mine" as const,
      ]) {
        await expectProblem(
          await api.raw(operation, {}, token),
          401,
          AuthenticationRequiredError.type,
        );
      }
      await expectProblem(
        await api.upload("image/png", Buffer.from("x"), {
          ...(token ? { token } : {}),
          idempotencyKey: hubIdempotencyKey(),
        }),
        401,
        AuthenticationRequiredError.type,
      );
    }
    for (const operation of bodyOperations) {
      const key =
        operation === "/articles/create" ||
        operation === "/articles/save-version"
          ? cast.key(author)
          : undefined;
      await expectProblem(
        await api.rawJSON(operation, "{not json", author.token, key),
        400,
        InvalidJSONError.type,
      );
    }
    const invalid: [ArticleOperation, unknown][] = [
      ["/articles/create", { title: "a\nb" }],
      [
        "/articles/autosave",
        { article_id: "x", revision: 0, title: "t", body: "b" },
      ],
      ["/articles/save-version", { article_id: missingID, revision: 0 }],
      ["/articles/set-slug", { article_id: missingID, slug: "Not A Slug" }],
      ["/articles/publish", { article_id: "x", revision: 1 }],
      ["/articles/unpublish", { article_id: "x" }],
      ["/articles/delete", {}],
      ["/articles/list-mine", { limit: 51 }],
      ["/articles/get-mine", { article_id: "x" }],
      ["/articles/list-versions", {}],
      ["/articles/get-version", { article_id: missingID, version: 0 }],
      ["/articles/get", { owner: author.handle, slug: "a--b" }],
    ];
    for (const [operation, body] of invalid) {
      await expectProblem(
        await api.raw(operation, body, author.token, cast.key(author)),
        400,
        ValidationFailedError.type,
      );
    }
    await expectProblem(
      await api.raw(
        "/articles/list-mine",
        { pagination_key: "not-a-key" },
        author.token,
      ),
      400,
      InvalidPaginationKeyError.type,
    );
  } finally {
    cast.cleanup();
  }
});

test("another user's draft is not found by any operation of the author", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = apis(request, "sgp").articles;
  try {
    const author = await cast.silver("sgp");
    const other = await cast.silver("sgp");
    const draft = await expectMyArticle(await api.create({}, author), 201);
    for (const operation of ownOperations) {
      await expectProblem(
        await api.raw(
          operation,
          ownRequest(operation, draft.article_id),
          other.token,
          cast.key(other),
        ),
        404,
        HubArticleNotFoundError.type,
      );
    }
    await expectProblem(
      await api.getVersion(
        { article_id: draft.article_id, version: 1 },
        author.token,
      ),
      404,
      HubArticleNotFoundError.type,
    );
  } finally {
    cast.cleanup();
  }
});

test("writes refuse a stale revision, a taken slug, an unknown tag, and an incomplete Article", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = apis(request, "sgp").articles;
  try {
    const author = await cast.silver("sgp");
    const first = await publishArticle(api, author);
    const draft = await expectMyArticle(await api.create({}, author), 201);
    const id = draft.article_id;

    await expectProblem(
      await api.autosave(
        { article_id: id, revision: 7, title: "t", body: "b" },
        author.token,
      ),
      409,
      HubArticleConflictError.type,
    );
    await expectProblem(
      await api.saveVersion({ article_id: id, revision: 7 }, author),
      409,
      HubArticleConflictError.type,
    );
    await expectProblem(
      await api.publish({ article_id: id, revision: 7 }, author.token),
      409,
      HubArticleConflictError.type,
    );
    await expectProblem(
      await api.setSlug({ article_id: id, slug: first.slug }, author.token),
      409,
      HubArticleSlugTakenError.type,
    );
    await expectProblem(
      await api.autosave(
        {
          article_id: id,
          revision: 1,
          title: "t",
          body: "b",
          tags: ["no-such-tag" as never],
        },
        author.token,
      ),
      422,
      HubPostTagUnknownErrorType,
    );
    const incomplete = await api.publish(
      { article_id: id, revision: 1 },
      author.token,
    );
    await expectProblem(incomplete, 422, HubArticleIncompleteErrorType);
    expect((await incomplete.json()).missing).toEqual([
      "slug",
      "title",
      "body",
    ]);

    // A published Article cannot save a version that readers cannot read.
    const blank = await expectStatus(
      await api.autosave(
        {
          article_id: first.id,
          revision: first.revision,
          title: "",
          body: "words",
        },
        author.token,
      ),
    );
    const refused = await api.saveVersion(
      { article_id: first.id, revision: blank.revision },
      author,
    );
    await expectProblem(refused, 422, HubArticleIncompleteErrorType);
    expect((await refused.json()).missing).toEqual(["title"]);
  } finally {
    cast.cleanup();
  }
});

test("a slug changes at once in every region and the old one is free, Tamil letters included", async ({
  request,
}) => {
  const cast = new Cast(request);
  const sgp = apis(request, "sgp").articles;
  const usa = apis(request, "usa1").articles;
  try {
    const author = await cast.silver("sgp");
    const reader = await cast.user("usa1");
    const article = await publishArticle(sgp, author);
    const tamil = `தமிழ்-கட்டுரை-${randomUUID()}`;
    expect(
      await expectStatus(
        await sgp.setSlug(
          { article_id: article.id, slug: tamil },
          author.token,
        ),
      ),
    ).toMatchObject({ slug: tamil });
    await expectProblem(
      await usa.get({ owner: author.handle, slug: article.slug }, reader.token),
      404,
      HubPostNotFoundError.type,
    );
    const read = await expectArticle(
      await usa.get({ owner: author.handle, slug: tamil }, reader.token),
    );
    expect(read.post).toMatchObject({ article: { slug: tamil } });
    await publishArticle(sgp, author, { slug: article.slug });
  } finally {
    cast.cleanup();
  }
});

test("the eleventh version drops the first", async ({ request }) => {
  const cast = new Cast(request);
  const api = apis(request, "sgp").articles;
  try {
    const author = await cast.silver("sgp");
    const draft = await expectMyArticle(await api.create({}, author), 201);
    const id = draft.article_id;
    for (let n = 1; n <= 11; n++) {
      await expectStatus(
        await api.saveVersion({ article_id: id, revision: 1 }, author),
      );
    }
    const list = await expectVersionList(
      await api.listVersions({ article_id: id }, author.token),
    );
    expect(list.versions.map((v) => v.version)).toEqual([
      11, 10, 9, 8, 7, 6, 5, 4, 3, 2,
    ]);
    await expectProblem(
      await api.getVersion({ article_id: id, version: 1 }, author.token),
      404,
      HubArticleNotFoundError.type,
    );
    expect(
      await expectVersion(
        await api.getVersion({ article_id: id, version: 2 }, author.token),
      ),
    ).toMatchObject({ version: 2, body: "", images: [] });
  } finally {
    cast.cleanup();
  }
});

test("list-mine pages by last change and filters by state, and count-mine counts", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = apis(request, "sgp").articles;
  try {
    const author = await cast.silver("sgp");
    const published = await publishArticle(api, author, { title: "Out" });
    const drafts = [];
    for (const title of ["One", "Two"]) {
      drafts.push(
        await expectMyArticle(await api.create({ title }, author), 201),
      );
    }
    const first = await expectArticleList(
      await api.listMine({ limit: 2 }, author.token),
    );
    expect(first.articles.map((a) => a.title)).toEqual(["Two", "One"]);
    const key = first.next_pagination_key;
    expect(key).toBeDefined();
    const second = await expectArticleList(
      await api.listMine(
        { limit: 2, pagination_key: key as string },
        author.token,
      ),
    );
    expect(second.articles.map((a) => a.article_id)).toEqual([published.id]);
    expect(second.next_pagination_key).toBeUndefined();
    // A key pages only the list it came from.
    await expectProblem(
      await api.listMine(
        { state: "draft", pagination_key: key as string },
        author.token,
      ),
      400,
      InvalidPaginationKeyError.type,
    );
    const filtered = await expectArticleList(
      await api.listMine({ state: "published" }, author.token),
    );
    expect(filtered.articles.map((a) => a.article_id)).toEqual([published.id]);

    const counts = await api.countMine(author.token);
    expect(counts.status(), await counts.text()).toBe(200);
    expect(await counts.json()).toEqual({
      draft: drafts.length,
      published: 1,
      unpublished: 0,
      limit: 200,
    });
  } finally {
    cast.cleanup();
  }
});

test("the Article limit and the daily post limit refuse a create and a publish", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = apis(request, "sgp").articles;
  try {
    const author = await cast.silver("sgp");
    const draft = await expectMyArticle(await api.create({}, author), 201);
    const saved = await expectStatus(
      await api.autosave(
        { article_id: draft.article_id, revision: 1, title: "t", body: "b" },
        author.token,
      ),
    );
    await expectStatus(
      await api.setSlug(
        { article_id: draft.article_id, slug: `slug-${randomUUID()}` },
        author.token,
      ),
    );
    insertHubPosts(author.did, "sgp", 100);
    await expectProblem(
      await api.publish(
        { article_id: draft.article_id, revision: saved.revision },
        author.token,
      ),
      429,
      HubPostLimitReachedError.type,
    );
    insertHubArticleDrafts(author.did, "sgp", 199);
    await expectProblem(
      await api.create({}, author),
      429,
      HubArticleLimitReachedError.type,
    );
  } finally {
    cast.cleanup();
  }
});

test("a downgraded author cannot write, and can still read, unpublish, and delete", async ({
  request,
}) => {
  const cast = new Cast(request);
  const sgp = apis(request, "sgp");
  try {
    const author = await cast.silver("sgp");
    const article = await publishArticle(sgp.articles, author);
    await cast.downgrade(author);
    const api = sgp.articles;

    const writes: [ArticleOperation, unknown][] = [
      ["/articles/create", {}],
      [
        "/articles/autosave",
        { article_id: article.id, revision: 1, title: "t", body: "b" },
      ],
      ["/articles/save-version", { article_id: article.id, revision: 1 }],
      ["/articles/set-slug", { article_id: article.id, slug: "free-slug" }],
      ["/articles/publish", { article_id: article.id, revision: 1 }],
    ];
    for (const [operation, body] of writes) {
      await expectProblem(
        await api.raw(operation, body, author.token, cast.key(author)),
        403,
        PlanRequiredErrorType,
      );
    }
    await expectProblem(
      await api.upload("image/png", makePNG(32, 32), {
        token: author.token,
        idempotencyKey: cast.key(author),
      }),
      403,
      PlanRequiredErrorType,
    );

    await expectArticle(
      await api.get({ owner: author.handle, slug: article.slug }, author.token),
    );
    await expectMyArticle(
      await api.getMine({ article_id: article.id }, author.token),
    );
    await expectPost(
      await sgp.posts.setReplies(
        { post_id: article.id as PostID, allow_replies: false },
        author.token,
      ),
      200,
    );
    await expectNoContent(
      await api.unpublish({ article_id: article.id }, author.token),
    );
    await expectNoContent(
      await api.remove({ article_id: article.id }, author.token),
    );
  } finally {
    cast.cleanup();
  }
});

test("an Article in a follower's Timeline takes replies, a quote, and a Repeat from another region, and unpublish hides them all", async ({
  request,
}) => {
  const cast = new Cast(request);
  const sgp = apis(request, "sgp");
  const usa = apis(request, "usa1");
  try {
    const author = await cast.silver("sgp", "Followed Writer");
    // A free account reads, replies, quotes, and repeats (ART-GEN-004).
    const reader = await cast.user("usa1", "Follower");
    await followSettled(
      usa.follows,
      reader.token,
      author.handle,
      cast.key(reader),
    );
    const article = await publishArticle(sgp.articles, author, {
      title: "For followers",
    });
    const postID = article.id as PostID;

    const timeline = async () =>
      (await expectTimeline(await usa.posts.timeline({}, reader.token))).posts;
    await expect
      .poll(async () => (await timeline()).map((p) => p.post_id), {
        timeout: 30_000,
        intervals: [500],
      })
      .toContain(postID);
    expect((await timeline()).find((p) => p.post_id === postID)).toMatchObject({
      kind: "article",
      article: { title: "For followers", excerpt: "Some words." },
    });

    const reply = await usa.replies.reply(
      { owner: author.handle, post_id: postID, body: "Well said" },
      reader.token,
      cast.key(reader),
    );
    expect([200, 202], await reply.text()).toContain(reply.status());
    const quote = await expectPost(
      await usa.quotes.create(
        {
          target: {
            type: "timeline_post",
            owner: author.handle,
            post_id: postID,
          },
          body: "Read this",
        },
        reader,
      ),
      201,
    );
    expect(quote.embed).toMatchObject({
      post: { post_id: postID, article: { title: "For followers" } },
    });
    const repeat = await usa.repeats.repeat(
      { owner: author.handle, post_id: postID },
      reader,
    );
    expect(repeat.status(), await repeat.text()).toBe(201);

    const replies = async () =>
      (
        await expectReplies(
          await sgp.replies.list(
            { owner: author.handle, post_id: postID },
            author.token,
          ),
        )
      ).replies.map((r) => r.body);
    await expect
      .poll(replies, { timeout: 30_000, intervals: [500] })
      .toEqual(["Well said"]);
    const quoteIDs = async () =>
      (
        await expectQuotes(
          await sgp.quotes.list(
            { owner: author.handle, post_id: postID },
            author.token,
          ),
        )
      ).posts.map((p) => p.post_id);
    await expect
      .poll(quoteIDs, { timeout: 30_000, intervals: [500] })
      .toEqual([quote.post_id]);
    const kindList = await expectList(
      await usa.posts.list(
        { owner: author.handle, kind: "article" },
        reader.token,
      ),
    );
    expect(kindList.posts.map((p) => p.post_id)).toEqual([postID]);
    const readerList = await expectList(
      await sgp.posts.list({ owner: reader.handle }, author.token),
    );
    expect(readerList.posts.find((p) => p.post_id === postID)).toMatchObject({
      kind: "article",
      repeated_by: { handle: reader.handle },
    });
    // The post operations do not write an Article (ART-PUB-009).
    await expectProblem(
      await sgp.posts.edit(
        { post_id: postID, revision: 1, body: "x" },
        author.token,
      ),
      404,
      HubPostNotFoundError.type,
    );
    await expectProblem(
      await sgp.posts.remove({ post_id: postID }, author.token),
      404,
      HubPostNotFoundError.type,
    );

    await expectNoContent(
      await sgp.articles.unpublish({ article_id: article.id }, author.token),
    );
    expect((await timeline()).map((p) => p.post_id)).not.toContain(postID);
    expect(
      (await timeline()).find((p) => p.post_id === quote.post_id)?.embed,
    ).toMatchObject({ state: "unavailable" });
    for (const [posts, token] of [
      [sgp.posts, author.token],
      [usa.posts, reader.token],
    ] as const) {
      await expectProblem(
        await posts.get({ owner: author.handle, post_id: postID }, token),
        404,
        HubPostNotFoundError.type,
      );
      expect(
        (await expectList(await posts.list({ owner: author.handle }, token)))
          .posts,
      ).toEqual([]);
    }
    expect(
      (
        await expectList(
          await sgp.posts.list({ owner: reader.handle }, author.token),
        )
      ).posts.map((p) => p.post_id),
    ).not.toContain(postID);

    await expectStatus(
      await sgp.articles.publish(
        { article_id: article.id, revision: article.revision },
        author.token,
      ),
    );
    expect((await timeline()).map((p) => p.post_id)).toContain(postID);
    await expect
      .poll(replies, { timeout: 30_000, intervals: [500] })
      .toEqual(["Well said"]);
    await expect
      .poll(quoteIDs, { timeout: 30_000, intervals: [500] })
      .toEqual([quote.post_id]);
  } finally {
    cast.cleanup();
  }
});

test("articles/get answers 503 hub-post-unavailable when the author's region does not answer", async ({
  request,
}) => {
  const cast = new Cast(request);
  const sgp = apis(request, "sgp").articles;
  const usa = apis(request, "usa1").articles;
  let owner: PostUser | undefined;
  try {
    const author = await cast.silver("sgp");
    const reader = await cast.user("usa1");
    const article = await publishArticle(sgp, author);
    owner = author;
    setHubHome(author.did, "gone");
    await expectProblem(
      await usa.get({ owner: author.handle, slug: article.slug }, reader.token),
      503,
      HubPostUnavailableError.type,
    );
  } finally {
    if (owner !== undefined) setHubHome(owner.did, owner.tenant);
    cast.cleanup();
  }
});

test("the mesh serves an Article to the viewer's tenant and refuses every other request", async ({
  request,
  apiCoverage,
}) => {
  const cast = new Cast(request);
  const sgp = apis(request, "sgp").articles;
  const unreachableDID = randomHubUserDID();
  const unreachableAlias = `e2e-${randomUUID().replaceAll("-", "").slice(0, 20)}`;
  try {
    const author = await cast.silver("sgp");
    const viewer = await cast.user("usa1");
    const local = await cast.user("sgp");
    const article = await publishArticle(sgp, author, { body: "mesh words" });
    const wanted: MeshGetArticleRequest = {
      owner_hub_user_did: author.did,
      viewer_hub_user_did: viewer.did,
      viewer_handle: viewer.handle,
      slug: article.slug,
    };
    const peer = (
      body: unknown,
      options: { from?: "usa1" | "deu"; rawBody?: string } = {},
    ) =>
      meshPeerRequest(options.from ?? "usa1", "sgp", body, apiCoverage, {
        path: "/api/mesh/articles/get",
        ...(options.rawBody === undefined ? {} : { rawBody: options.rawBody }),
      });
    const relay = (
      body: unknown,
      options: { authorization?: string | null; rawBody?: string } = {},
    ) =>
      meshRelayRequest(
        "usa1",
        "/mesh/articles/get",
        body,
        apiCoverage,
        options,
      );

    for (const response of [peer(wanted), relay(wanted)]) {
      expect(response.status, JSON.stringify(response.body)).toBe(200);
      expect(response.body as MeshArticle).toMatchObject({
        body: "mesh words",
        images: [],
        post: { owner_hub_user_did: author.did, kind: "article" },
      });
    }
    for (const response of [
      peer(undefined, { rawBody: "{not json" }),
      relay(undefined, { rawBody: "{not json" }),
    ]) {
      expect(response.status).toBe(400);
      expect(response.body).toMatchObject({ type: InvalidJSONError.type });
    }
    for (const response of [
      peer({ ...wanted, slug: "" }),
      relay({ ...wanted, slug: "" }),
    ]) {
      expect(response.status).toBe(400);
      expect(response.body).toMatchObject({ type: ValidationFailedError.type });
    }
    for (const response of [
      peer({ ...wanted, slug: "no-such-slug" }),
      relay({ ...wanted, slug: "no-such-slug" }),
    ]) {
      expect(response.status, JSON.stringify(response.body)).toBe(404);
      expect(response.body).toMatchObject({ type: HubPostNotFoundError.type });
    }
    // deu does not home the viewer, and a wrong handle is not the viewer.
    for (const response of [
      peer(wanted, { from: "deu" }),
      relay({ ...wanted, viewer_handle: local.handle }),
    ]) {
      expect(response.status, JSON.stringify(response.body)).toBe(404);
      expect(response.body).toMatchObject({ type: ProfileNotFoundError.type });
      expect(JSON.stringify(response.body)).not.toContain("mesh words");
    }
    for (const authorization of [null, "Bearer wrong"]) {
      const refused = relay(wanted, { authorization });
      expect(refused.status, JSON.stringify(refused.body)).toBe(401);
      expect(refused.body).toMatchObject({
        type: "vetchium-problem-details/mesh-relay-authentication-required",
      });
    }
    // ind1 cannot reach its directory in CI (config/ci/ind1.json).
    const blind = meshPeerRequest("sgp", "ind1", wanted, apiCoverage, {
      path: "/api/mesh/articles/get",
    });
    seedGlobalHubPrincipal(unreachableDID, "ind1", unreachableAlias);
    const forwarded = meshRelayRequest(
      "sgp",
      "/mesh/articles/get",
      {
        ...wanted,
        owner_hub_user_did: unreachableDID,
        viewer_hub_user_did: local.did,
        viewer_handle: local.handle,
      } satisfies MeshGetArticleRequest,
      apiCoverage,
    );
    for (const response of [blind, forwarded]) {
      expect(response.status, JSON.stringify(response.body)).toBe(503);
      expect(response.body).toMatchObject({
        type: ProfileUnavailableError.type,
      });
    }
  } finally {
    cleanupGlobalHubPrincipal(unreachableDID, unreachableAlias);
    cast.cleanup();
  }
});
