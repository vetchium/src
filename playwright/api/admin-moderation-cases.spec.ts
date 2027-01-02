import { randomUUID } from "node:crypto";
import type { APIRequestContext } from "@playwright/test";
import type { AdminPermission } from "typespec/admin/authorization/types";
import type {
  ListModerationCasesRequest,
  ModerationCase,
} from "typespec/admin/moderation/moderation";
import type { ReportTarget } from "typespec/hub/moderation/moderation";
import { AdminAuthenticationRequiredError } from "typespec/problem/admin/authentication";
import { AdminPermissionRequiredError } from "typespec/problem/admin/authorization";
import {
  ModerationCaseNotFoundError,
  ModerationTargetNotFoundError,
} from "typespec/problem/admin/moderation";
import { InvalidPaginationKeyError } from "typespec/problem/common";
import {
  InvalidJSONError,
  ValidationFailedError,
} from "typespec/problem/details";
import {
  auditEventJSONForTenant,
  sqlLiteral,
  type TestTenant,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { uniqueOrgDomain } from "../lib/dev-dns.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import {
  expectImage,
  HubArticlesAPI,
  publishArticle,
} from "../lib/hub-articles.ts";
import {
  Cast,
  expectPost,
  expectProblem,
  expectReply,
  HubPostsAPI,
  HubRepliesAPI,
  type PostUser,
} from "../lib/hub-posts.ts";
import {
  AdminModerationAPI,
  cleanupCastCases,
  cleanupModerationCases,
  HubReportsAPI,
  type ModerationOperation,
} from "../lib/moderation.ts";
import {
  cleanupOrg,
  loginOrg,
  OrgsAPI,
  orgDID,
  type SignedUpOrg,
  signupOrg,
} from "../lib/orgs-api.ts";
import { cleanupOutbox, publishedOpening } from "../lib/orgs-applications.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import { makePNG } from "../lib/profile-picture-fixture.ts";

const missingID = "0".repeat(20) + "a".repeat(20);
const missingCaseID = "01890000-0000-7000-8000-000000000000";

function apis(request: APIRequestContext, tenant: TestTenant = "sgp") {
  const hub = new HubAPI(request, tenant);
  return {
    hub,
    posts: new HubPostsAPI(hub),
    replies: new HubRepliesAPI(hub),
    articles: new HubArticlesAPI(hub),
    reports: new HubReportsAPI(hub),
  };
}

async function writePost(
  request: APIRequestContext,
  author: PostUser,
  body = "A post under review",
) {
  return expectPost(
    await apis(request, author.tenant).posts.create({ body }, author),
    201,
  );
}

async function writeReply(
  request: APIRequestContext,
  cast: Cast,
  author: PostUser,
  postID: string,
  body: string,
): Promise<string> {
  const reply = await expectReply(
    await apis(request, author.tenant).replies.reply(
      { owner: author.handle, post_id: postID, body },
      author.token,
      cast.key(author),
    ),
    200,
  );
  return reply.reply_id;
}

async function report(
  request: APIRequestContext,
  reporter: PostUser,
  target: ReportTarget,
  reasonCode: "V102" | "V302" = "V102",
): Promise<void> {
  const response = await apis(request, reporter.tenant).reports.report(
    { target, reason_code: reasonCode },
    reporter,
  );
  expect(response.status(), await response.text()).toBe(202);
}

/** An Org with one published Opening. */
async function hiringOrg(api: OrgsAPI, org: SignedUpOrg) {
  const token = await loginOrg(api, org);
  return (await publishedOpening(api, token, org, { title: "Reviewed role" }))
    .opening;
}

function cleanupHiringOrg(domain: string): void {
  if (domain === "") return;
  cleanupModerationCases("sgp", [orgDID(domain)]);
  cleanupOutbox(domain);
  cleanupOrg(domain);
}

test("opens the case of every reference form", async ({ request }) => {
  const cast = new Cast(request);
  const admin = new AdminModerationAPI(request);
  const orgsAPI = new OrgsAPI(request, "sgp");
  let domain = "";
  try {
    const author = await cast.silver("sgp", "Referenced Author");
    const elsewhere = await cast.user("usa1", "Elsewhere");
    const { hub, articles } = apis(request);
    const alias = `alias-${randomUUID().replaceAll("-", "").slice(0, 18)}`;
    const aliasKey = hubIdempotencyKey();
    author.keys.push(aliasKey);
    const claim = await hub.setAlias(
      { profile_alias: alias },
      { token: author.token, idempotencyKey: aliasKey },
    );
    expect([200, 202, 204], await claim.text()).toContain(claim.status());
    const post = await writePost(request, author, "Referenced words");
    const replyID = await writeReply(
      request,
      cast,
      author,
      post.post_id,
      "Referenced reply",
    );
    const article = await publishArticle(articles, author, {
      title: "Referenced Article",
      allowReplies: true,
    });
    const articleReplyID = await writeReply(
      request,
      cast,
      author,
      article.id,
      "Reply on an Article",
    );
    domain = uniqueOrgDomain();
    const org = await signupOrg(orgsAPI, domain);
    const opening = await hiringOrg(orgsAPI, org);

    const moderator = admin.moderator(["admin:moderate_content"]);
    const profile = `${HUB_PORTAL}/u/${author.handle}`;
    const openingURL = `${HUB_PORTAL}/org/${domain}/openings/${opening.opening_number}`;
    await expect
      .poll(async () =>
        (await admin.open({ reference: alias }, moderator.token)).status(),
      )
      .toBe(200);

    const user = await admin.openCase(profile, moderator);
    expect(user).toMatchObject({
      target_type: "hub_user",
      target: { handle: author.handle },
      state: "closed",
      status: "visible",
      open_reports: 0,
      total_reports: 0,
      reason_codes: [],
    });
    for (const reference of [
      author.handle,
      alias,
      `  ${author.handle.toUpperCase()}  `,
    ]) {
      const again = await admin.openCase(reference, moderator);
      expect(again.case_id, reference).toBe(user.case_id);
    }

    const expected = [
      {
        references: [`${profile}/posts/${post.post_id}`],
        target_type: "post",
        target: { handle: author.handle, excerpt: "Referenced words" },
      },
      {
        references: [`${profile}/posts/${post.post_id}/replies/${replyID}`],
        target_type: "reply",
        target: { handle: author.handle, excerpt: "Referenced reply" },
      },
      {
        references: [
          `${profile}/articles/${article.slug}`,
          `${HUB_PORTAL}/u/${alias}/articles/${article.slug}`,
        ],
        target_type: "article",
        target: { handle: author.handle, title: "Referenced Article" },
      },
      {
        references: [
          `${profile}/articles/${article.slug}/replies/${articleReplyID}`,
        ],
        target_type: "reply",
        target: { handle: author.handle, excerpt: "Reply on an Article" },
      },
      {
        references: [`${HUB_PORTAL}/org/${domain}`, domain],
        target_type: "org",
        target: { domain },
      },
      {
        references: [openingURL],
        target_type: "opening",
        target: { domain, title: "Reviewed role" },
      },
    ];
    for (const { references, target_type, target } of expected) {
      const [first = "", ...others] = references;
      const found = await admin.openCase(first, moderator);
      expect(found, first).toMatchObject({ target_type, target });
      for (const reference of [first, ...others]) {
        const again = await admin.openCase(reference, moderator);
        expect(again.case_id, reference).toBe(found.case_id);
      }
    }

    // Opening a case that exists adds no event.
    const events = auditEventJSONForTenant(
      "sgp",
      `entity_id = ${sqlLiteral(user.case_id)}
       AND action = 'admin.moderation-case.opened'`,
    );
    expect(events).toHaveLength(1);
    expect(events[0]?.actor_id).toBe(moderator.adminUserID);
    expect(events[0]?.payload).toEqual({ target_type: "hub_user" });

    const unknown = [
      "no-such-person-0000",
      elsewhere.handle,
      `org-${randomUUID()}.example.test`,
      "not a reference",
      `http://example.com/u/${author.handle}`,
      `ftp://vetchium.localhost/u/${author.handle}`,
      `${HUB_PORTAL}/timeline`,
      `${profile}/posts/${missingID}`,
      `${profile}/articles/no-such-article`,
      `${profile}/posts/${post.post_id}/replies/${missingID}`,
      `${HUB_PORTAL}/org/${domain}/openings/999`,
      `${openingURL}/apply`,
    ];
    for (const reference of unknown) {
      await test.step(reference, async () => {
        await expectProblem(
          await admin.open({ reference }, moderator.token),
          404,
          ModerationTargetNotFoundError.type,
        );
      });
    }
  } finally {
    admin.cleanup();
    cleanupHiringOrg(domain);
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("reads the target of a case as it is now", async ({ request }) => {
  const cast = new Cast(request);
  const admin = new AdminModerationAPI(request);
  const orgsAPI = new OrgsAPI(request, "sgp");
  let domain = "";
  try {
    const author = await cast.silver("sgp", "Read Author");
    const { posts, articles } = apis(request);
    const post = await writePost(request, author, "First words");
    const replyID = await writeReply(
      request,
      cast,
      author,
      post.post_id,
      "Reply words",
    );
    const image = await expectImage(
      await articles.upload("image/png", makePNG(32, 24), {
        token: author.token,
        idempotencyKey: cast.key(author),
      }),
    );
    const markdown = `Look ![a picture](article-image:${image.image_id})`;
    const article = await publishArticle(articles, author, {
      title: "Pictured",
      body: markdown,
    });
    domain = uniqueOrgDomain();
    const org = await signupOrg(orgsAPI, domain);
    const opening = await hiringOrg(orgsAPI, org);

    const moderator = admin.moderator(["admin:moderate_content"]);
    const profile = `${HUB_PORTAL}/u/${author.handle}`;
    const read = async (reference: string) =>
      admin.getCase(
        { case_id: (await admin.openCase(reference, moderator)).case_id },
        moderator,
      );

    const postURL = `${profile}/posts/${post.post_id}`;
    const edited = await posts.edit(
      { post_id: post.post_id, body: "Edited words", revision: post.revision },
      author.token,
    );
    expect(edited.status(), await edited.text()).toBe(200);
    const postCase = await read(postURL);
    expect(postCase.content).toMatchObject({
      words_removed: false,
      body: "Edited words",
      images: [],
    });
    expect(postCase.account).toBeUndefined();
    expect(postCase.reports).toEqual([]);
    expect(postCase.decisions).toEqual([]);
    expect(postCase.allowed_actions).toEqual(["hide"]);

    const replyCase = await read(`${postURL}/replies/${replyID}`);
    expect(replyCase.content).toMatchObject({
      words_removed: false,
      body: "Reply words",
    });

    const articleCase = await read(`${profile}/articles/${article.slug}`);
    expect(articleCase.content).toMatchObject({
      words_removed: false,
      title: "Pictured",
      body: markdown,
    });
    const signed = articleCase.content?.images ?? [];
    expect(signed.map((i) => i.image_id)).toEqual([image.image_id]);
    const url = new URL(signed[0]?.url ?? "");
    expect(url.host).toBe("media.sgp.localhost");
    expect(url.searchParams.get("X-Amz-Expires")).toBe("600");
    const loaded = await request.get(url.toString());
    expect(loaded.status()).toBe(200);
    expect(loaded.headers()["content-type"]).toBe("image/png");

    const openingCase = await read(
      `${HUB_PORTAL}/org/${domain}/openings/${opening.opening_number}`,
    );
    expect(openingCase.content?.opening).toMatchObject({
      title: "Reviewed role",
      description: "Build **reliable** services",
    });

    const userCase = await read(author.handle);
    expect(userCase.content).toBeUndefined();
    expect(userCase.account).toMatchObject({
      handle: author.handle,
      display_name: "Read Author",
      state: "active",
      plan: "hub-silver-tier",
    });
    // Suspending needs its own permission.
    expect(userCase.allowed_actions).toEqual([]);

    const orgCase = await read(domain);
    expect(orgCase.content).toBeUndefined();
    expect(orgCase.account).toMatchObject({ domain, state: "active" });

    const suspender = admin.moderator(["admin:suspend_accounts"]);
    for (const found of [userCase, orgCase]) {
      const theirs = await admin.getCase({ case_id: found.case_id }, suspender);
      expect(theirs.allowed_actions).toEqual(["suspend"]);
    }
    for (const permission of [
      "admin:view_moderation",
      "admin:delete_content",
    ] satisfies AdminPermission[]) {
      const viewer = admin.moderator([permission]);
      const theirs = await admin.getCase({ case_id: postCase.case_id }, viewer);
      expect(theirs.allowed_actions, permission).toEqual([]);
    }

    const removed = await posts.remove({ post_id: post.post_id }, author.token);
    expect(removed.status(), await removed.text()).toBe(204);
    const after = await admin.getCase({ case_id: postCase.case_id }, moderator);
    expect(after.content).toMatchObject({ words_removed: true });
    expect(after.content?.body).toBeUndefined();
    expect(after.allowed_actions).toEqual([]);
  } finally {
    admin.cleanup();
    cleanupHiringOrg(domain);
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("lists, filters, pages, and counts cases", async ({ request }) => {
  const cast = new Cast(request);
  const admin = new AdminModerationAPI(request);
  try {
    const author = await cast.silver("sgp", "Listed Author");
    const other = await cast.user("sgp", "Unreported");
    const reporter = await cast.user("sgp", "First Reporter");
    const second = await cast.user("usa1", "Second Reporter");
    const post = await writePost(request, author, "Listed words");
    const moderator = admin.moderator(["admin:moderate_content"]);

    // Oldest first: a closed case, then two reported ones.
    const closed = await admin.openCase(other.handle, moderator);
    const postTarget: ReportTarget = {
      type: "post",
      owner: author.handle,
      post_id: post.post_id,
    };
    await report(request, reporter, postTarget);
    await report(
      request,
      reporter,
      { type: "hub_user", address: author.handle },
      "V302",
    );
    const postCase = await admin.openCase(
      `${HUB_PORTAL}/u/${author.handle}/posts/${post.post_id}`,
      moderator,
    );
    const userCase = await admin.openCase(author.handle, moderator);
    const mine = [closed.case_id, postCase.case_id, userCase.case_id];

    const listed = async (
      filters: ListModerationCasesRequest,
    ): Promise<string[]> => {
      const cases: ModerationCase[] = await admin.casesSince(
        filters,
        closed.last_activity_at,
        moderator,
      );
      for (const found of cases) {
        if (filters.state) expect(found.state).toBe(filters.state);
        if (filters.status) expect(found.status).toBe(filters.status);
        if (filters.target_type) {
          expect(found.target_type).toBe(filters.target_type);
        }
        if (filters.reason_code) {
          expect(found.reason_codes).toContain(filters.reason_code);
        }
      }
      return cases.map((c) => c.case_id).filter((id) => mine.includes(id));
    };
    // Newest activity first.
    expect(await listed({})).toEqual([
      userCase.case_id,
      postCase.case_id,
      closed.case_id,
    ]);
    expect(await listed({ state: "open" })).toEqual([
      userCase.case_id,
      postCase.case_id,
    ]);
    expect(await listed({ state: "closed" })).toEqual([closed.case_id]);
    expect(await listed({ target_type: "post" })).toEqual([postCase.case_id]);
    expect(await listed({ reason_code: "V302" })).toEqual([userCase.case_id]);
    expect(await listed({ status: "visible" })).toHaveLength(3);
    expect(await listed({ status: "hidden" })).toEqual([]);

    const first = await admin.listCases({ limit: 1 }, moderator);
    expect(first.cases).toHaveLength(1);
    const key = first.next_pagination_key ?? "";
    expect(key).not.toBe("");
    const next = await admin.listCases(
      { limit: 1, pagination_key: key },
      moderator,
    );
    expect(next.cases).toHaveLength(1);
    expect(next.cases[0]?.case_id).not.toBe(first.cases[0]?.case_id);
    for (const body of [
      { pagination_key: key, state: "open" as const },
      { pagination_key: `${key}x` },
    ]) {
      await expectProblem(
        await admin.list(body, moderator.token),
        400,
        InvalidPaginationKeyError.type,
      );
    }

    const counts = await admin.countCases(moderator);
    const { total, ...types } = counts;
    expect(total).toBe(Object.values(types).reduce((sum, n) => sum + n, 0));
    expect(counts.post).toBeGreaterThanOrEqual(1);
    expect(counts.hub_user).toBeGreaterThanOrEqual(1);

    // Reports page newest first.
    await report(request, second, postTarget);
    const reports = await admin.getCase(
      { case_id: postCase.case_id, limit: 1 },
      moderator,
    );
    expect(reports.allowed_actions).toEqual(["dismiss_reports", "hide"]);
    expect(reports.total_reports).toBe(2);
    expect(reports.reports.map((r) => r.reporter_handle)).toEqual([
      second.handle,
    ]);
    const reportKey = reports.next_pagination_key ?? "";
    const older = await admin.getCase(
      { case_id: postCase.case_id, limit: 1, pagination_key: reportKey },
      moderator,
    );
    expect(older.reports.map((r) => r.reporter_handle)).toEqual([
      reporter.handle,
    ]);
    expect(older.next_pagination_key).toBeUndefined();
    await expectProblem(
      await admin.get(
        { case_id: userCase.case_id, pagination_key: reportKey },
        moderator.token,
      ),
      400,
      InvalidPaginationKeyError.type,
    );
  } finally {
    admin.cleanup();
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("guards the case operations by permission and shape", async ({
  request,
}) => {
  const admin = new AdminModerationAPI(request);
  const cast = new Cast(request);
  try {
    const user = await cast.user("sgp", "Guarded");
    const reference = user.handle;
    const nobody = admin.moderator([]);
    const viewer = admin.moderator(["admin:view_moderation"]);
    const remover = admin.moderator(["admin:delete_content"]);
    const suspender = admin.moderator(["admin:suspend_accounts"]);
    const opened = await admin.openCase(reference, suspender);

    const reads: { operation: ModerationOperation; body: unknown }[] = [
      { operation: "list-moderation-cases", body: {} },
      { operation: "count-moderation-cases", body: {} },
      {
        operation: "get-moderation-case",
        body: { case_id: opened.case_id },
      },
    ];
    const open = {
      operation: "open-moderation-case" as const,
      body: { reference },
    };
    for (const { operation, body } of [...reads, open]) {
      await test.step(operation, async () => {
        await expectProblem(
          await admin.raw(operation, body),
          401,
          AdminAuthenticationRequiredError.type,
        );
        await expectProblem(
          await admin.raw(operation, body, nobody.token),
          403,
          AdminPermissionRequiredError.type,
        );
        await expectProblem(
          await admin.rawJSON(operation, "{", suspender.token),
          400,
          InvalidJSONError.type,
        );
      });
    }
    // Each permission that changes something also reads.
    for (const moderator of [viewer, remover, suspender]) {
      for (const { operation, body } of reads) {
        const response = await admin.raw(operation, body, moderator.token);
        expect(response.status(), await response.text()).toBe(200);
      }
    }
    for (const moderator of [viewer, remover]) {
      await expectProblem(
        await admin.open({ reference }, moderator.token),
        403,
        AdminPermissionRequiredError.type,
      );
    }

    const invalid: {
      operation: ModerationOperation;
      body: unknown;
      fields: string[];
    }[] = [
      {
        operation: "list-moderation-cases",
        body: { limit: 51 },
        fields: ["limit"],
      },
      {
        operation: "list-moderation-cases",
        body: { state: "done", target_type: "message" },
        fields: ["state", "target_type"],
      },
      {
        operation: "get-moderation-case",
        body: { case_id: "one" },
        fields: ["case_id"],
      },
      {
        operation: "open-moderation-case",
        body: { reference: "  " },
        fields: ["reference"],
      },
    ];
    for (const { operation, body, fields } of invalid) {
      const response = await admin.raw(operation, body, suspender.token);
      expect(response.status(), await response.text()).toBe(400);
      const problem = (await response.json()) as {
        type: string;
        fields: string[];
      };
      expect(problem.type).toBe(ValidationFailedError.type);
      expect(problem.fields).toEqual(fields);
    }
    await expectProblem(
      await admin.get({ case_id: missingCaseID }, suspender.token),
      404,
      ModerationCaseNotFoundError.type,
    );
  } finally {
    admin.cleanup();
    cleanupCastCases(cast);
    cast.cleanup();
  }
});
