import { randomUUID } from "node:crypto";
import type { APIRequestContext } from "@playwright/test";
import type { ReportTarget } from "typespec/hub/moderation/moderation";
import { IdempotencyKeyConflictError } from "typespec/problem/common";
import {
  InvalidJSONError,
  ValidationFailedError,
} from "typespec/problem/details";
import { AuthenticationRequiredError } from "typespec/problem/hub/authentication";
import {
  ReportLimitReachedError,
  ReportOwnTargetError,
  ReportTargetNotFoundError,
  ReportUnavailableError,
} from "typespec/problem/hub/moderation";
import {
  auditEventJSONForTenant,
  setHubUserState,
  sqlLiteral,
  type TestTenant,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { uniqueOrgDomain } from "../lib/dev-dns.ts";
import { HubAPI } from "../lib/hub-api.ts";
import { setHubHome } from "../lib/hub-applicant.ts";
import { HubArticlesAPI, publishArticle } from "../lib/hub-articles.ts";
import {
  Cast,
  expectPost,
  expectProblem,
  expectReply,
  HubPostsAPI,
  HubQuotesAPI,
  HubRepliesAPI,
  type PostUser,
} from "../lib/hub-posts.ts";
import {
  AdminModerationAPI,
  cleanupCastCases,
  cleanupModerationCases,
  HubReportsAPI,
  seedAuthor,
} from "../lib/moderation.ts";
import {
  cleanupOrg,
  loginOrg,
  OrgsAPI,
  orgDID,
  signupOrg,
} from "../lib/orgs-api.ts";
import {
  cleanupOutbox,
  openingContent,
  publishedOpening,
} from "../lib/orgs-applications.ts";
import { HUB_PORTAL } from "../lib/portals.ts";

const missingID = "0".repeat(20) + "a".repeat(20);

function apis(request: APIRequestContext, tenant: TestTenant) {
  const hub = new HubAPI(request, tenant);
  return {
    posts: new HubPostsAPI(hub),
    replies: new HubRepliesAPI(hub),
    articles: new HubArticlesAPI(hub),
    reports: new HubReportsAPI(hub),
  };
}

async function writePost(
  request: APIRequestContext,
  author: PostUser,
): Promise<string> {
  const post = await expectPost(
    await apis(request, author.tenant).posts.create(
      { body: "A post to report" },
      author,
    ),
    201,
  );
  return post.post_id;
}

async function writeReply(
  request: APIRequestContext,
  cast: Cast,
  replier: PostUser,
  owner: PostUser,
  postID: string,
): Promise<string> {
  const reply = await expectReply(
    await apis(request, replier.tenant).replies.reply(
      { owner: owner.handle, post_id: postID, body: "A reply to report" },
      replier.token,
      cast.key(replier),
    ),
    200,
  );
  return reply.reply_id;
}

for (const scenario of [
  { name: "the reporter's region", tenant: "sgp" },
  { name: "another region", tenant: "usa1" },
] as const) {
  test(`reports each target type in ${scenario.name}`, async ({ request }) => {
    const tenant: TestTenant = scenario.tenant;
    const cast = new Cast(request);
    const admin = new AdminModerationAPI(request, tenant);
    const orgsAPI = new OrgsAPI(request, tenant);
    let domain = "";
    try {
      const reporter = await cast.user("sgp", "Reporter");
      const owner = await seedAuthor(cast, tenant, "Reported Author");
      // The reply is on a third user's post, so its author, not the post's
      // owner, is who the report reaches.
      const host = await cast.silver("sgp", "Thread Host");
      const postID = await writePost(request, owner);
      const article = await publishArticle(
        apis(request, tenant).articles,
        owner,
      );
      const hostPostID = await writePost(request, host);
      const replyID = await writeReply(request, cast, owner, host, hostPostID);
      const quote = await expectPost(
        await new HubQuotesAPI(new HubAPI(request, tenant)).create(
          {
            target: {
              type: "timeline_post",
              owner: host.handle,
              post_id: hostPostID,
            },
            body: "A quote to report",
          },
          owner,
        ),
        201,
      );
      domain = uniqueOrgDomain();
      const org = await signupOrg(orgsAPI, domain);
      const ownerToken = await loginOrg(orgsAPI, org);
      const { opening } = await publishedOpening(orgsAPI, ownerToken, org);

      const moderator = admin.moderator(["admin:moderate_content"]);
      const targets: { target: ReportTarget; reference: string }[] = [
        {
          target: { type: "post", owner: owner.handle, post_id: postID },
          reference: `${HUB_PORTAL}/u/${owner.handle}/posts/${postID}`,
        },
        {
          target: {
            type: "post",
            owner: owner.handle,
            post_id: quote.post_id,
          },
          reference: `${HUB_PORTAL}/u/${owner.handle}/posts/${quote.post_id}`,
        },
        {
          target: { type: "article", owner: owner.handle, post_id: article.id },
          reference: `${HUB_PORTAL}/u/${owner.handle}/articles/${article.slug}`,
        },
        {
          target: {
            type: "reply",
            owner: host.handle,
            post_id: hostPostID,
            reply_id: replyID,
          },
          reference: `${HUB_PORTAL}/u/${host.handle}/posts/${hostPostID}/replies/${replyID}`,
        },
        {
          target: {
            type: "opening",
            domain: org.domain,
            opening_number: opening.opening_number,
          },
          reference: `${HUB_PORTAL}/org/${org.domain}/openings/${opening.opening_number}`,
        },
        {
          target: { type: "hub_user", address: owner.handle },
          reference: owner.handle,
        },
        { target: { type: "org", domain: org.domain }, reference: org.domain },
      ];

      const reports = apis(request, "sgp").reports;
      for (const { target, reference } of targets) {
        const note = `Secret note ${randomUUID()}`;
        const response = await reports.report(
          { target, reason_code: "V102", note },
          reporter,
        );
        expect(response.status(), await response.text()).toBe(202);
        expect(response.headers()["cache-control"]).toBe("no-store");
        expect(await response.text()).toBe("");
        // A second open report of one reporter adds nothing (MOD-REP-008).
        const again = await reports.report(
          { target, reason_code: "V101" },
          reporter,
        );
        expect(again.status(), await again.text()).toBe(202);

        // Opening a case that no report made would show no report.
        await expect
          .poll(async () => {
            const found = await admin.openCase(reference, moderator);
            return found.total_reports;
          })
          .toBe(1);
        const found = await admin.openCase(reference, moderator);
        expect(found).toMatchObject({
          target_type: target.type,
          state: "open",
          status: "visible",
          open_reports: 1,
          reason_codes: ["V102"],
        });
        const read = await admin.getCase({ case_id: found.case_id }, moderator);
        expect(read.reports).toEqual([
          expect.objectContaining({
            reason_code: "V102",
            note,
            reporter_handle: reporter.handle,
            state: "open",
          }),
        ]);

        const events = auditEventJSONForTenant(
          tenant,
          `entity_id = ${sqlLiteral(found.case_id)}
           AND action = 'moderation.report.added'`,
        );
        expect(events).toHaveLength(1);
        expect(events[0]?.payload).toEqual({
          target_type: target.type,
          reason_code: "V102",
        });
        expect(JSON.stringify(events)).not.toContain(note);
      }
    } finally {
      admin.cleanup();
      if (domain !== "") {
        cleanupModerationCases(tenant, [orgDID(domain, tenant)]);
        cleanupOutbox(domain, tenant);
        cleanupOrg(domain, tenant);
      }
      cleanupCastCases(cast);
      cast.cleanup();
    }
  });
}

test("refuses a report of what the reporter cannot read", async ({
  request,
}) => {
  const cast = new Cast(request);
  const orgsAPI = new OrgsAPI(request, "sgp");
  let domain = "";
  try {
    const reporter = await cast.user("sgp", "Reporter");
    const owner = await seedAuthor(cast, "usa1", "Author");
    const { reports } = apis(request, "sgp");
    const theirs = apis(request, "usa1");
    const postID = await writePost(request, owner);
    const removedID = await writePost(request, owner);
    const removed = await theirs.posts.remove(
      { post_id: removedID },
      owner.token,
    );
    expect(removed.status(), await removed.text()).toBe(204);
    const replyID = await writeReply(request, cast, owner, owner, postID);
    const article = await publishArticle(theirs.articles, owner);
    const unpublished = await publishArticle(theirs.articles, owner);
    const gone = await theirs.articles.unpublish(
      { article_id: unpublished.id },
      owner.token,
    );
    expect(gone.status(), await gone.text()).toBe(204);

    const inactive = await cast.user("sgp", "Inactive");
    setHubUserState(inactive.email, "disabled");
    domain = uniqueOrgDomain();
    const org = await signupOrg(orgsAPI, domain);
    const ownerToken = await loginOrg(orgsAPI, org);
    const draft = await orgsAPI.createOpening(ownerToken, {
      content: openingContent("A draft"),
      hiring_manager_email: org.emailAddress,
      recruiter_email: org.emailAddress,
      team_member_emails: [],
    });
    expect(draft.status(), await draft.text()).toBe(201);
    const draftNumber = ((await draft.json()) as { opening_number: number })
      .opening_number;

    const unknownDomain = `org-${randomUUID()}.example.test`;
    const author = owner.handle;
    const targets: ReportTarget[] = [
      { type: "hub_user", address: "no-such-person-0000" },
      { type: "hub_user", address: inactive.handle },
      { type: "post", owner: author, post_id: missingID },
      { type: "post", owner: author, post_id: removedID },
      { type: "post", owner: author, post_id: article.id },
      { type: "article", owner: author, post_id: postID },
      { type: "article", owner: author, post_id: unpublished.id },
      { type: "reply", owner: author, post_id: postID, reply_id: missingID },
      { type: "reply", owner: author, post_id: article.id, reply_id: replyID },
      { type: "org", domain: unknownDomain },
      { type: "opening", domain: unknownDomain, opening_number: 1 },
      { type: "opening", domain: org.domain, opening_number: draftNumber },
      { type: "opening", domain: org.domain, opening_number: 999 },
    ];
    for (const target of targets) {
      await test.step(JSON.stringify(target), async () => {
        await expectProblem(
          await reports.report({ target, reason_code: "V101" }, reporter),
          404,
          ReportTargetNotFoundError.type,
        );
      });
    }
  } finally {
    if (domain !== "") {
      cleanupOutbox(domain);
      cleanupOrg(domain);
    }
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("refuses a report of the reporter's own item or account", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const reporter = await cast.silver("sgp", "Reporter");
    const other = await seedAuthor(cast, "usa1", "Other");
    const { articles, reports } = apis(request, "sgp");
    const postID = await writePost(request, reporter);
    const article = await publishArticle(articles, reporter);
    const theirPostID = await writePost(request, other);
    const replyID = await writeReply(
      request,
      cast,
      reporter,
      other,
      theirPostID,
    );
    const targets: ReportTarget[] = [
      { type: "post", owner: reporter.handle, post_id: postID },
      { type: "article", owner: reporter.handle, post_id: article.id },
      {
        type: "reply",
        owner: other.handle,
        post_id: theirPostID,
        reply_id: replyID,
      },
      { type: "hub_user", address: reporter.handle },
    ];
    for (const target of targets) {
      await test.step(target.type, async () => {
        await expectProblem(
          await reports.report({ target, reason_code: "V101" }, reporter),
          422,
          ReportOwnTargetError.type,
        );
      });
    }
  } finally {
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("refuses a malformed, anonymous, or conflicting report", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const reporter = await cast.user("sgp", "Reporter");
    const owner = await cast.user("sgp", "Author");
    const { reports } = apis(request, "sgp");
    const target: ReportTarget = { type: "hub_user", address: owner.handle };

    const cases: { body: unknown; fields: string[] }[] = [
      { body: { target, reason_code: "V901" }, fields: ["note"] },
      { body: { target, reason_code: "V303" }, fields: ["reason_code"] },
      {
        body: { target, reason_code: "V101", note: "x".repeat(1001) },
        fields: ["note"],
      },
      {
        body: {
          target: { type: "hub_user", domain: "example.com" },
          reason_code: "V101",
        },
        fields: ["target.domain", "target.address"],
      },
      {
        body: { target: { type: "message" }, reason_code: "V101" },
        fields: ["target.type"],
      },
    ];
    for (const { body, fields } of cases) {
      const response = await reports.raw(
        body,
        reporter.token,
        cast.key(reporter),
      );
      expect(response.status(), await response.text()).toBe(400);
      const problem = (await response.json()) as {
        type: string;
        fields: string[];
      };
      expect(problem.type).toBe(ValidationFailedError.type);
      expect(problem.fields).toEqual(fields);
    }
    await expectProblem(
      await reports.raw({ target, reason_code: "V101" }, reporter.token),
      400,
      ValidationFailedError.type,
    );
    await expectProblem(
      await reports.rawJSON("{", reporter.token, cast.key(reporter)),
      400,
      InvalidJSONError.type,
    );
    await expectProblem(
      await reports.raw(
        { target, reason_code: "V101" },
        undefined,
        cast.key(reporter),
      ),
      401,
      AuthenticationRequiredError.type,
    );

    const key = cast.key(reporter);
    const first = await reports.report(
      { target, reason_code: "V101" },
      reporter,
      key,
    );
    expect(first.status(), await first.text()).toBe(202);
    await expectProblem(
      await reports.report({ target, reason_code: "V102" }, reporter, key),
      409,
      IdempotencyKeyConflictError.type,
    );
  } finally {
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("replays a report whose target is gone", async ({ request }) => {
  const cast = new Cast(request);
  try {
    const reporter = await cast.user("sgp", "Reporter");
    const owner = await seedAuthor(cast, "usa1", "Author");
    const { reports } = apis(request, "sgp");
    const postID = await writePost(request, owner);
    const report = {
      target: { type: "post", owner: owner.handle, post_id: postID },
      reason_code: "V201",
    } as const;
    const key = cast.key(reporter);
    const first = await reports.report(report, reporter, key);
    expect(first.status(), await first.text()).toBe(202);
    const removed = await apis(request, "usa1").posts.remove(
      { post_id: postID },
      owner.token,
    );
    expect(removed.status(), await removed.text()).toBe(204);

    const replay = await reports.report(report, reporter, key);
    expect(replay.status(), await replay.text()).toBe(202);
    await expectProblem(
      await reports.report(report, reporter),
      404,
      ReportTargetNotFoundError.type,
    );
  } finally {
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("allows twenty reports in a day", async ({ request }) => {
  const cast = new Cast(request);
  try {
    const reporter = await cast.user("sgp", "Reporter");
    const owner = await cast.user("usa1", "Author");
    const { reports } = apis(request, "sgp");
    const report = {
      target: { type: "hub_user", address: owner.handle },
      reason_code: "V101",
    } as const;
    // A refused report does not count.
    await expectProblem(
      await reports.report(
        {
          target: { type: "post", owner: owner.handle, post_id: missingID },
          reason_code: "V101",
        },
        reporter,
      ),
      404,
      ReportTargetNotFoundError.type,
    );
    const key = cast.key(reporter);
    for (let n = 0; n < 20; n++) {
      const response = await reports.report(
        report,
        reporter,
        n === 0 ? key : undefined,
      );
      expect(response.status(), `report ${n}: ${await response.text()}`).toBe(
        202,
      );
    }
    await expectProblem(
      await reports.report(report, reporter),
      429,
      ReportLimitReachedError.type,
    );
    // A replay is not a new report.
    const replay = await reports.report(report, reporter, key);
    expect(replay.status(), await replay.text()).toBe(202);
  } finally {
    cleanupCastCases(cast);
    cast.cleanup();
  }
});

test("answers unavailable when the target's region does not answer", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const reporter = await cast.user("sgp", "Reporter");
    const owner = await cast.user("usa1", "Author");
    const { reports } = apis(request, "sgp");
    const report = {
      target: { type: "hub_user", address: owner.handle },
      reason_code: "V101",
    } as const;
    setHubHome(owner.did, "gone");
    try {
      await expectProblem(
        await reports.report(report, reporter),
        503,
        ReportUnavailableError.type,
      );
    } finally {
      setHubHome(owner.did, owner.tenant);
    }
    const again = await reports.report(report, reporter);
    expect(again.status(), await again.text()).toBe(202);
  } finally {
    cleanupCastCases(cast);
    cast.cleanup();
  }
});
