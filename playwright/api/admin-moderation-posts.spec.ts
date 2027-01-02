import type { APIRequestContext } from "@playwright/test";
import { AdminAuthenticationRequiredError } from "typespec/problem/admin/authentication";
import { AdminPermissionRequiredError } from "typespec/problem/admin/authorization";
import {
  ModerationCaseNotFoundError,
  ModerationCaseVersionConflictError,
  ModerationStateConflictError,
} from "typespec/problem/admin/moderation";
import {
  InvalidJSONError,
  ValidationFailedError,
} from "typespec/problem/details";
import { HubArticleNotFoundError } from "typespec/problem/hub/articles";
import { ContentHiddenError } from "typespec/problem/hub/moderation";
import {
  HubPostNotFoundError,
  HubReplyNotFoundError,
} from "typespec/problem/hub/posts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI } from "../lib/hub-api.ts";
import {
  expectArticle,
  expectArticleList,
  expectMyArticle,
  HubArticlesAPI,
  publishArticle,
} from "../lib/hub-articles.ts";
import {
  Cast,
  expectAuthorReplies,
  expectList,
  expectNoContent,
  expectPost,
  expectProblem,
  expectReplies,
  expectReply,
  expectTimeline,
  HubPostsAPI,
  HubQuotesAPI,
  HubRepeatsAPI,
  HubRepliesAPI,
  type PostUser,
} from "../lib/hub-posts.ts";
import {
  AdminModerationAPI,
  cleanupCastCases,
  expectDecided,
  HubReportsAPI,
  type ModerationOperation,
  seedAuthor,
} from "../lib/moderation.ts";
import { HUB_PORTAL } from "../lib/portals.ts";

const missingCaseID = "01890000-0000-7000-8000-000000000000";

const label = {
  reason_code: "V201",
  author_text: "This breaks a rule.",
  decided_at: expect.any(String),
};

function apis(request: APIRequestContext, user: PostUser) {
  const hub = new HubAPI(request, user.tenant);
  return {
    posts: new HubPostsAPI(hub),
    replies: new HubRepliesAPI(hub),
    quotes: new HubQuotesAPI(hub),
    repeats: new HubRepeatsAPI(hub),
    articles: new HubArticlesAPI(hub),
  };
}

/** What `viewer` gets for a post in its two post reads: the post, or nothing. */
async function seenPost(
  request: APIRequestContext,
  viewer: PostUser,
  owner: PostUser,
  postID: string,
) {
  const { posts } = apis(request, viewer);
  const response = await posts.get(
    { owner: owner.handle, post_id: postID },
    viewer.token,
  );
  const listed = (
    await expectList(await posts.list({ owner: owner.handle }, viewer.token))
  ).posts.find((post) => post.post_id === postID);
  if (response.status() !== 200) {
    await expectProblem(response, 404, HubPostNotFoundError.type);
    expect(listed).toBeUndefined();
    return undefined;
  }
  const post = await expectPost(response, 200);
  expect(listed?.moderation).toEqual(post.moderation);
  return post;
}

test("hides, restores, and deletes a post and a quote", async ({ request }) => {
  const cast = new Cast(request);
  const admin = new AdminModerationAPI(request);
  try {
    const author = await cast.silver("sgp", "Decided Author");
    const quoter = await cast.silver("sgp", "Quoter");
    const far = await cast.user("usa1", "Far Reader");
    const own = apis(request, author);
    const post = await expectPost(
      await own.posts.create({ body: "Words under review" }, author),
      201,
    );
    const quote = await expectPost(
      await apis(request, quoter).quotes.create(
        {
          target: {
            type: "timeline_post",
            owner: author.handle,
            post_id: post.post_id,
          },
          body: "Quoting",
        },
        quoter,
      ),
      201,
    );
    const moderator = admin.moderator(["admin:moderate_content"]);
    const remover = admin.moderator(["admin:delete_content"]);
    const reference = (owner: PostUser, postID: string) =>
      `${HUB_PORTAL}/u/${owner.handle}/posts/${postID}`;
    const found = await admin.openCase(
      reference(author, post.post_id),
      moderator,
    );
    const embedState = async (viewer: PostUser) =>
      (await seenPost(request, viewer, quoter, quote.post_id))?.embed?.state;
    const inOwnTimeline = async () =>
      (
        await expectTimeline(await own.posts.timeline({}, author.token))
      ).posts.find((item) => item.post_id === post.post_id);
    await expect.poll(inOwnTimeline).toBeDefined();

    await admin.hideCase(found.case_id, moderator, {
      reason_code: "V201",
      author_text: "This breaks a rule.",
      notify: true,
    });
    // The author alone keeps the words, with why they are hidden.
    const mine = await seenPost(request, author, author, post.post_id);
    expect(mine).toMatchObject({
      body: "Words under review",
      moderation: label,
    });
    await expect.poll(inOwnTimeline).toMatchObject({ moderation: label });
    for (const viewer of [quoter, far]) {
      expect(
        await seenPost(request, viewer, author, post.post_id),
      ).toBeUndefined();
    }
    for (const viewer of [author, quoter, far]) {
      expect(await embedState(viewer)).toBe("unavailable");
    }
    await expectProblem(
      await own.posts.edit(
        { post_id: post.post_id, body: "Changed", revision: post.revision },
        author.token,
      ),
      409,
      ContentHiddenError.type,
    );
    await expectProblem(
      await own.posts.setReplies(
        { post_id: post.post_id, allow_replies: false },
        author.token,
      ),
      409,
      ContentHiddenError.type,
    );
    await expectProblem(
      await apis(request, quoter).replies.reply(
        { owner: author.handle, post_id: post.post_id, body: "Too late" },
        quoter.token,
        cast.key(quoter),
      ),
      404,
      HubPostNotFoundError.type,
    );
    await expectProblem(
      await apis(request, quoter).repeats.repeat(
        { owner: author.handle, post_id: post.post_id },
        quoter,
      ),
      404,
      HubPostNotFoundError.type,
    );

    await admin.restoreCase(found.case_id, moderator);
    for (const viewer of [author, quoter, far]) {
      const restored = await seenPost(request, viewer, author, post.post_id);
      expect(restored?.body).toBe("Words under review");
      expect(restored?.moderation).toBeUndefined();
      expect(await embedState(viewer)).toBe("post");
    }

    // The quote is content of its own.
    const quoteCase = await admin.openCase(
      reference(quoter, quote.post_id),
      moderator,
    );
    await admin.hideCase(quoteCase.case_id, moderator);
    for (const viewer of [author, far]) {
      expect(
        await seenPost(request, viewer, quoter, quote.post_id),
      ).toBeUndefined();
    }
    expect(
      (await seenPost(request, quoter, quoter, quote.post_id))?.moderation,
    ).toMatchObject({ reason_code: "V102" });
    await admin.restoreCase(quoteCase.case_id, moderator);
    expect((await seenPost(request, far, quoter, quote.post_id))?.body).toBe(
      "Quoting",
    );

    await admin.hideCase(found.case_id, moderator);
    await expectProblem(
      await admin.remove(
        {
          case_id: found.case_id,
          version: await admin.version(found.case_id, moderator),
          reason_code: "V401",
        },
        moderator.token,
      ),
      403,
      AdminPermissionRequiredError.type,
    );
    await admin.deleteCase(found.case_id, remover);
    for (const viewer of [author, quoter, far]) {
      expect(
        await seenPost(request, viewer, author, post.post_id),
      ).toBeUndefined();
      expect(await embedState(viewer)).toBe("unavailable");
    }
    expect(
      (await admin.getCase({ case_id: found.case_id }, moderator)).status,
    ).toBe("deleted");

    await admin.hideCase(quoteCase.case_id, moderator);
    await admin.deleteCase(quoteCase.case_id, remover);
    for (const viewer of [author, quoter, far]) {
      expect(
        await seenPost(request, viewer, quoter, quote.post_id),
      ).toBeUndefined();
    }
  } finally {
    admin.cleanup();
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("hides, restores, and deletes a reply from another region", async ({
  request,
}) => {
  const cast = new Cast(request);
  // A reply's case is with its author's region, not the post owner's.
  const admin = new AdminModerationAPI(request, "usa1");
  try {
    const owner = await cast.silver("sgp", "Post Owner");
    const replier = await seedAuthor(cast, "usa1", "Hidden Replier");
    const peer = await cast.silver("sgp", "Sub Replier");
    const far = await cast.user("usa1", "Far Reader");
    const post = await expectPost(
      await apis(request, owner).posts.create({ body: "A thread" }, owner),
      201,
    );
    const write = async (author: PostUser, body: string, parent?: string) =>
      expectReply(
        await apis(request, author).replies.reply(
          {
            owner: owner.handle,
            post_id: post.post_id,
            body,
            ...(parent ? { parent_reply_id: parent } : {}),
          },
          author.token,
          cast.key(author),
        ),
        200,
      );
    const reply = await write(replier, "Reply under review");
    // A sub-reply keeps the row of a hidden reply in the thread.
    await write(peer, "An answer", reply.reply_id);
    const row = async (viewer: PostUser) =>
      (
        await expectReplies(
          await apis(request, viewer).replies.list(
            { owner: owner.handle, post_id: post.post_id },
            viewer.token,
          ),
        )
      ).replies.find((item) => item.reply_id === reply.reply_id);
    const tab = async (viewer: PostUser) =>
      (
        await expectAuthorReplies(
          await apis(request, viewer).replies.listByAuthor(
            { owner: replier.handle },
            viewer.token,
          ),
        )
      ).replies.find((item) => item.reply_id === reply.reply_id);

    const moderator = admin.moderator(["admin:moderate_content"]);
    const remover = admin.moderator(["admin:delete_content"]);
    const found = await admin.openCase(
      `${HUB_PORTAL}/u/${owner.handle}/posts/${post.post_id}` +
        `/replies/${reply.reply_id}`,
      moderator,
    );
    const others = [owner, peer, far];

    await admin.hideCase(found.case_id, moderator, {
      reason_code: "V201",
      author_text: "This breaks a rule.",
    });
    // The post owner's region hears of it through the mesh.
    for (const viewer of others) {
      await expect
        .poll(async () => (await row(viewer))?.state)
        .toBe("placeholder");
      const hidden = await row(viewer);
      expect(hidden?.body).toBeUndefined();
      expect(hidden?.moderation).toBeUndefined();
    }
    expect(await row(replier)).toMatchObject({
      body: "Reply under review",
      moderation: label,
    });
    expect(await tab(replier)).toMatchObject({
      body: "Reply under review",
      moderation: label,
    });
    expect(await tab(owner)).toBeUndefined();
    expect(await tab(far)).toBeUndefined();
    await expectProblem(
      await apis(request, replier).replies.edit(
        { reply_id: reply.reply_id, body: "Changed", revision: reply.revision },
        replier.token,
      ),
      409,
      ContentHiddenError.type,
    );
    // The post owner cannot undo an administrator's hide.
    await expectProblem(
      await apis(request, owner).replies.unhide(
        { post_id: post.post_id, reply_id: reply.reply_id },
        owner.token,
      ),
      404,
      HubReplyNotFoundError.type,
    );

    await admin.restoreCase(found.case_id, moderator);
    for (const viewer of [...others, replier]) {
      await expect.poll(async () => (await row(viewer))?.state).toBe("live");
      const live = await row(viewer);
      expect(live?.body).toBe("Reply under review");
      expect(live?.moderation).toBeUndefined();
    }
    expect((await tab(far))?.body).toBe("Reply under review");

    await admin.hideCase(found.case_id, moderator);
    await admin.deleteCase(found.case_id, remover);
    for (const viewer of [...others, replier]) {
      await expect
        .poll(async () => (await row(viewer))?.state)
        .toBe("placeholder");
      expect((await row(viewer))?.body).toBeUndefined();
      expect(await tab(viewer)).toBeUndefined();
    }
  } finally {
    admin.cleanup();
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("hides, restores, and deletes an Article", async ({ request }) => {
  const cast = new Cast(request);
  const admin = new AdminModerationAPI(request);
  try {
    const author = await cast.silver("sgp", "Article Author");
    const peer = await cast.user("sgp", "Near Reader");
    const far = await cast.user("usa1", "Far Reader");
    const own = apis(request, author).articles;
    const article = await publishArticle(own, author, {
      title: "Under review",
      body: "Article words",
    });
    const moderator = admin.moderator(["admin:moderate_content"]);
    const remover = admin.moderator(["admin:delete_content"]);
    const found = await admin.openCase(
      `${HUB_PORTAL}/u/${author.handle}/articles/${article.slug}`,
      moderator,
    );
    const get = (viewer: PostUser) =>
      apis(request, viewer).articles.get(
        { owner: author.handle, slug: article.slug },
        viewer.token,
      );
    const mine = async () =>
      expectMyArticle(
        await own.getMine({ article_id: article.id }, author.token),
      );

    await admin.hideCase(found.case_id, moderator, {
      reason_code: "V201",
      author_text: "This breaks a rule.",
    });
    for (const viewer of [peer, far]) {
      // An Article is read as a post (ART-RD).
      await expectProblem(await get(viewer), 404, HubPostNotFoundError.type);
      expect(
        await seenPost(request, viewer, author, article.id),
      ).toBeUndefined();
    }
    expect((await expectArticle(await get(author))).post.moderation).toEqual(
      label,
    );
    expect((await mine()).moderation).toEqual(label);
    const listed = await expectArticleList(
      await own.listMine({ state: "published" }, author.token),
    );
    expect(
      listed.articles.find((item) => item.article_id === article.id),
    ).toMatchObject({ moderation: label });
    const { revision } = await mine();
    for (const write of [
      own.autosave(
        {
          article_id: article.id,
          revision,
          title: "Changed",
          body: "Changed",
        },
        author.token,
      ),
      own.setSlug(
        { article_id: article.id, slug: `${article.slug}-2` },
        author.token,
      ),
      own.publish({ article_id: article.id, revision }, author.token),
      own.unpublish({ article_id: article.id }, author.token),
      own.saveVersion({ article_id: article.id, revision }, author),
    ]) {
      await expectProblem(await write, 409, ContentHiddenError.type);
    }

    await admin.restoreCase(found.case_id, moderator);
    for (const viewer of [author, peer, far]) {
      const read = await expectArticle(await get(viewer));
      expect(read.body).toBe("Article words");
      expect(read.post.moderation).toBeUndefined();
    }

    // Restore gives an unpublished Article its own state back.
    await expectNoContent(
      await own.unpublish({ article_id: article.id }, author.token),
    );
    await admin.hideCase(found.case_id, moderator);
    await admin.restoreCase(found.case_id, moderator);
    expect((await mine()).state).toBe("unpublished");
    await expectProblem(await get(far), 404, HubPostNotFoundError.type);

    await admin.hideCase(found.case_id, moderator);
    await admin.deleteCase(found.case_id, remover);
    for (const viewer of [author, peer, far]) {
      await expectProblem(await get(viewer), 404, HubPostNotFoundError.type);
    }
    await expectProblem(
      await own.getMine({ article_id: article.id }, author.token),
      404,
      HubArticleNotFoundError.type,
    );
  } finally {
    admin.cleanup();
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("refuses decisions by permission, shape, version, and state", async ({
  request,
}) => {
  const cast = new Cast(request);
  const admin = new AdminModerationAPI(request);
  try {
    const author = await cast.silver("sgp", "Refused Author");
    const { posts } = apis(request, author);
    const post = await expectPost(
      await posts.create({ body: "Words that stay" }, author),
      201,
    );
    const moderator = admin.moderator(["admin:moderate_content"]);
    const remover = admin.moderator(["admin:delete_content"]);
    const viewer = admin.moderator(["admin:view_moderation"]);
    const suspender = admin.moderator(["admin:suspend_accounts"]);
    const found = await admin.openCase(
      `${HUB_PORTAL}/u/${author.handle}/posts/${post.post_id}`,
      moderator,
    );
    const version = () => admin.version(found.case_id, viewer);

    const operations: {
      operation: ModerationOperation;
      reasoned: boolean;
      allowed: typeof moderator;
      refused: (typeof moderator)[];
    }[] = [
      {
        operation: "dismiss-moderation-reports",
        reasoned: false,
        allowed: moderator,
        refused: [viewer, remover, suspender],
      },
      {
        operation: "hide-content",
        reasoned: true,
        allowed: moderator,
        refused: [viewer, remover, suspender],
      },
      {
        operation: "restore-content",
        reasoned: false,
        allowed: moderator,
        refused: [viewer, remover, suspender],
      },
      {
        operation: "delete-content",
        reasoned: true,
        allowed: remover,
        refused: [viewer, moderator, suspender],
      },
    ];
    for (const { operation, reasoned, allowed, refused } of operations) {
      await test.step(operation, async () => {
        const body = (caseID: string, at: number) => ({
          case_id: caseID,
          version: at,
          ...(reasoned ? { reason_code: "V102" } : {}),
        });
        const current = body(found.case_id, await version());
        await expectProblem(
          await admin.raw(operation, current),
          401,
          AdminAuthenticationRequiredError.type,
        );
        for (const other of refused) {
          await expectProblem(
            await admin.raw(operation, current, other.token),
            403,
            AdminPermissionRequiredError.type,
          );
        }
        await expectProblem(
          await admin.rawJSON(operation, "{", allowed.token),
          400,
          InvalidJSONError.type,
        );
        const invalid = await admin.raw(
          operation,
          { case_id: "one", version: 0, internal_note: " " },
          allowed.token,
        );
        expect(invalid.status(), await invalid.text()).toBe(400);
        expect(await invalid.json()).toMatchObject({
          type: ValidationFailedError.type,
          fields: [
            "case_id",
            "version",
            "internal_note",
            ...(reasoned ? ["reason_code"] : []),
          ],
        });
        await expectProblem(
          await admin.raw(operation, body(missingCaseID, 1), allowed.token),
          404,
          ModerationCaseNotFoundError.type,
        );
        await expectProblem(
          await admin.raw(
            operation,
            body(found.case_id, current.version + 1),
            allowed.token,
          ),
          409,
          ModerationCaseVersionConflictError.type,
        );
      });
    }
    // "Other" needs a text for the author.
    const other = await admin.raw(
      "hide-content",
      {
        case_id: found.case_id,
        version: await version(),
        reason_code: "V901",
      },
      moderator.token,
    );
    expect(await other.json()).toMatchObject({ fields: ["author_text"] });

    const conflicts = async (
      refused: [ModerationOperation, typeof moderator, boolean][],
    ) => {
      for (const [operation, by, reasoned] of refused) {
        await expectProblem(
          await admin.raw(
            operation,
            {
              case_id: found.case_id,
              version: await version(),
              ...(reasoned ? { reason_code: "V102" } : {}),
            },
            by.token,
          ),
          409,
          ModerationStateConflictError.type,
        );
      }
    };
    // Visible, with no report to dismiss. Delete never takes visible content.
    await conflicts([
      ["dismiss-moderation-reports", moderator, false],
      ["restore-content", moderator, false],
      ["delete-content", remover, true],
    ]);

    const reporter = await cast.user("sgp", "Reporter");
    const reported = await new HubReportsAPI(
      new HubAPI(request, reporter.tenant),
    ).report(
      {
        target: {
          type: "post",
          owner: author.handle,
          post_id: post.post_id,
        },
        reason_code: "V102",
      },
      reporter,
    );
    expect(reported.status(), await reported.text()).toBe(202);
    await expectDecided(
      await admin.dismissReports(
        {
          case_id: found.case_id,
          version: await version(),
          internal_note: "Nothing wrong",
        },
        moderator.token,
      ),
    );
    const dismissed = await admin.getCase({ case_id: found.case_id }, viewer);
    expect(dismissed).toMatchObject({
      state: "closed",
      status: "visible",
      reports: [{ state: "dismissed" }],
      decisions: [
        {
          action: "dismiss_reports",
          internal_note: "Nothing wrong",
          notify: false,
          decided_by_email: moderator.emailAddress,
        },
      ],
    });

    await admin.hideCase(found.case_id, moderator, {
      reason_code: "V901",
      author_text: "Explained.",
      internal_note: "Seen twice",
      notify: true,
    });
    const hidden = await admin.getCase({ case_id: found.case_id }, viewer);
    expect(hidden.decisions).toContainEqual(
      expect.objectContaining({
        action: "hide",
        reason_code: "V901",
        author_text: "Explained.",
        internal_note: "Seen twice",
        notify: true,
        decided_by_email: moderator.emailAddress,
      }),
    );
    await conflicts([["hide-content", moderator, true]]);

    // The author can still remove hidden content; nothing is left to decide.
    await expectNoContent(
      await posts.remove({ post_id: post.post_id }, author.token),
    );
    await conflicts([
      ["restore-content", moderator, false],
      ["delete-content", remover, true],
    ]);
    expect(
      (await admin.getCase({ case_id: found.case_id }, viewer)).content,
    ).toMatchObject({ words_removed: true });
  } finally {
    admin.cleanup();
    cleanupCastCases(cast);
    cast.cleanup();
  }
});
