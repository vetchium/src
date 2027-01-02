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
import {
  AuthenticationRequiredError,
  HubUserDisabledError,
  InvalidCredentialsError,
  InvalidPasswordResetTokenError,
} from "typespec/problem/hub/authentication";
import { HubFollowRefusedError } from "typespec/problem/hub/follows";
import { HubPostNotFoundError } from "typespec/problem/hub/posts";
import { ProfileNotFoundError } from "typespec/problem/hub/profile";
import { expect, test } from "../lib/admin-fixtures.ts";
import { deleteOrgVerificationRecord } from "../lib/dev-dns.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { type Applicant, apply } from "../lib/hub-applicant.ts";
import { HubFollowsAPI } from "../lib/hub-follows.ts";
import {
  Cast,
  expectPost,
  expectProblem,
  expectReplies,
  expectReply,
  HubPostsAPI,
  HubRepliesAPI,
  type PostUser,
} from "../lib/hub-posts.ts";
import { mailTexts } from "../lib/hub-signup.ts";
import {
  AdminModerationAPI,
  cleanupCastCases,
  expectDecided,
  type ModerationOperation,
  seedAuthor,
} from "../lib/moderation.ts";
import {
  cleanupOrg,
  loginOrg,
  OrgsAPI,
  type SignedUpOrg,
  signupOrg,
} from "../lib/orgs-api.ts";
import {
  cleanupOutbox,
  detailOf,
  publishedOpening,
} from "../lib/orgs-applications.ts";
import { emailedLinkToken, HUB_PORTAL } from "../lib/portals.ts";

const missingCaseID = "01890000-0000-7000-8000-000000000000";

const SUSPENSION = {
  reason_code: "V201",
  author_text: "Your account broke a rule.",
} as const;

/** The plain text of every moderation notice sent to `email`. */
async function notices(email: string): Promise<string[]> {
  return (await mailTexts(email)).filter((text) => text.includes("Concerns:"));
}

/** The `Decision:` line of every moderation notice, sorted. */
async function decisions(email: string): Promise<string[]> {
  return (await notices(email))
    .map((text) => /^Decision: (.*)$/m.exec(text)?.[1]?.trim() ?? "")
    .sort();
}

async function resetMails(email: string): Promise<string[]> {
  return (await mailTexts(email)).filter((text) =>
    text.includes("/reset-password"),
  );
}

test("suspends and reinstates a Hub user in both regions", async ({
  request,
}) => {
  test.setTimeout(240_000);
  const cast = new Cast(request);
  const admin = new AdminModerationAPI(request);
  const orgAPI = new OrgsAPI(request, "usa1");
  let org: SignedUpOrg | undefined;
  try {
    const suspect = await cast.silver("sgp", "Suspect Person");
    const neighbour = await cast.silver("sgp", "Neighbour");
    const far = await seedAuthor(cast, "usa1", "Far Poster");
    const hubOf = (user: PostUser) => new HubAPI(request, user.tenant);
    const posts = (user: PostUser) => new HubPostsAPI(hubOf(user));
    const replies = (user: PostUser) => new HubRepliesAPI(hubOf(user));

    const own = await expectPost(
      await posts(suspect).create({ body: "Unmistakable words" }, suspect),
      201,
    );
    const farPost = await expectPost(
      await posts(far).create({ body: "A thread abroad" }, far),
      201,
    );
    const reply = await expectReply(
      await replies(suspect).reply(
        { owner: far.handle, post_id: farPost.post_id, body: "From sgp" },
        suspect.token,
        cast.key(suspect),
      ),
      200,
    );
    const threadHasReply = async () =>
      (
        await expectReplies(
          await replies(far).list(
            { owner: far.handle, post_id: farPost.post_id },
            far.token,
          ),
        )
      ).replies.some((item) => item.reply_id === reply.reply_id);
    await expect.poll(threadHasReply).toBe(true);

    org = await signupOrg(orgAPI);
    const owner = await loginOrg(orgAPI, org);
    const { opening } = await publishedOpening(orgAPI, owner, org);
    const applicant: Applicant = {
      tenant: suspect.tenant,
      email: suspect.email,
      did: suspect.did,
      token: suspect.token,
      alias: suspect.handle,
      handle: suspect.handle,
      hub: hubOf(suspect),
    };
    const application = await apply(
      applicant,
      org.domain,
      opening.opening_number,
    );
    const applicationState = async () =>
      (
        await detailOf(
          orgAPI,
          owner,
          opening.opening_number,
          application.application_number,
        )
      ).state;
    expect(await applicationState()).toBe("submitted");

    const requested = await hubOf(suspect).post(
      "/request-password-reset",
      { email_address: suspect.email },
      { idempotencyKey: cast.key(suspect) },
    );
    expect(requested.status(), await requested.text()).toBe(202);
    await expect
      .poll(() => resetMails(suspect.email), { timeout: 30_000 })
      .toHaveLength(1);
    const resetToken = emailedLinkToken(
      (await resetMails(suspect.email))[0] ?? "",
      "/reset-password",
      "sgp",
    );

    // A content decision with notify names the kind of item, never its words.
    const content = admin.moderator(["admin:moderate_content"]);
    const postCase = await admin.openCase(
      `${HUB_PORTAL}/u/${suspect.handle}/posts/${own.post_id}`,
      content,
    );
    await admin.hideCase(postCase.case_id, content, {
      ...SUSPENSION,
      notify: true,
    });
    await expect
      .poll(() => decisions(suspect.email), { timeout: 30_000 })
      .toEqual(["Hidden"]);
    const hiddenNotice = (await notices(suspect.email))[0] ?? "";
    expect(hiddenNotice).toContain("Concerns: Your post");
    expect(hiddenNotice).toContain("Reason: V201 Harassment or hate");
    expect(hiddenNotice).toContain(SUSPENSION.author_text);
    expect(hiddenNotice).not.toContain("Unmistakable words");
    // MOD-NTC-002: stored content is named by its link.
    expect(hiddenNotice).toContain(
      `${HUB_PORTAL}/u/${suspect.handle}/posts/${own.post_id}?`,
    );
    await admin.restoreCase(postCase.case_id, content);

    const suspender = admin.moderator(["admin:suspend_accounts"]);
    const account = await admin.openCase(suspect.handle, suspender);
    await expectDecided(
      await admin.suspend(
        {
          case_id: account.case_id,
          version: account.version,
          ...SUSPENSION,
        },
        suspender.token,
      ),
    );

    // MOD-USR-001, MOD-USR-002: no session, no reset, and the reason only
    // after the right password.
    await expectProblem(
      await hubOf(suspect).get("/my-info", suspect.token),
      401,
      AuthenticationRequiredError.type,
    );
    const login = (password: string) =>
      hubOf(suspect).post("/login", {
        email_address: suspect.email,
        password,
      });
    const refused = await login(suspect.password);
    expect(refused.status()).toBe(403);
    expect(await refused.json()).toMatchObject({
      type: HubUserDisabledError.type,
      ...SUSPENSION,
    });
    const wrong = await login(`${suspect.password}-wrong`);
    expect(wrong.status()).toBe(401);
    const wrongBody = await wrong.json();
    expect(wrongBody.type).toBe(InvalidCredentialsError.type);
    expect(wrongBody).not.toHaveProperty("reason_code");
    const again = await hubOf(suspect).post(
      "/request-password-reset",
      { email_address: suspect.email },
      { idempotencyKey: cast.key(suspect) },
    );
    expect(again.status(), await again.text()).toBe(202);
    await expectProblem(
      await hubOf(suspect).post(
        "/complete-password-reset",
        {
          reset_token: resetToken,
          new_password: `${suspect.password}-new`,
        },
        { idempotencyKey: cast.key(suspect) },
      ),
      401,
      InvalidPasswordResetTokenError.type,
    );

    // MOD-USR-003, MOD-USR-004: nothing of the user shows in either region.
    for (const viewer of [neighbour, far]) {
      await expect
        .poll(
          async () =>
            (
              await hubOf(viewer).readProfile(
                { address: suspect.handle },
                viewer.token,
              )
            ).status(),
          { timeout: 30_000 },
        )
        .toBe(404);
      await expectProblem(
        await hubOf(viewer).readProfile(
          { address: suspect.handle },
          viewer.token,
        ),
        404,
        ProfileNotFoundError.type,
      );
      await expectProblem(
        await posts(viewer).get(
          { owner: suspect.handle, post_id: own.post_id },
          viewer.token,
        ),
        404,
        HubPostNotFoundError.type,
      );
      await expectProblem(
        await posts(viewer).list({ owner: suspect.handle }, viewer.token),
        404,
        ProfileNotFoundError.type,
      );
    }
    await expect.poll(threadHasReply, { timeout: 30_000 }).toBe(false);
    await expectProblem(
      await replies(neighbour).reply(
        { owner: suspect.handle, post_id: own.post_id, body: "Too late" },
        neighbour.token,
        cast.key(neighbour),
      ),
      404,
      HubPostNotFoundError.type,
    );
    await expectProblem(
      await new HubFollowsAPI(hubOf(neighbour)).follow(
        { user: suspect.handle },
        neighbour.token,
        hubIdempotencyKey(),
      ),
      HubFollowRefusedError.status,
      HubFollowRefusedError.type,
    );

    // MOD-USR-005.
    await expect.poll(applicationState, { timeout: 60_000 }).toBe("withdrawn");

    const suspended = await admin.getCase(
      { case_id: account.case_id },
      suspender,
    );
    expect(suspended.status).toBe("suspended");
    await expectDecided(
      await admin.reinstate(
        {
          case_id: account.case_id,
          version: suspended.version,
          notify: true,
        },
        suspender.token,
      ),
    );
    // The restore and the suspension did not ask for an email.
    await expect
      .poll(() => decisions(suspect.email), { timeout: 30_000 })
      .toEqual(["Hidden", "Reinstated"]);
    const reinstated = (await notices(suspect.email)).find((text) =>
      text.includes("Decision: Reinstated"),
    );
    expect(reinstated).toContain("Concerns: Your account");
    expect(reinstated).not.toContain("Reason:");
    // The request made while suspended sent nothing.
    expect(await resetMails(suspect.email)).toHaveLength(1);

    // MOD-USR-007: the account works again, and no session comes back.
    await expectProblem(
      await hubOf(suspect).get("/my-info", suspect.token),
      401,
      AuthenticationRequiredError.type,
    );
    const back = await login(suspect.password);
    expect(back.status(), await back.text()).toBe(200);
    await expectPost(
      await posts(neighbour).get(
        { owner: suspect.handle, post_id: own.post_id },
        neighbour.token,
      ),
      200,
    );
    await expect
      .poll(
        async () =>
          (
            await posts(far).get(
              { owner: suspect.handle, post_id: own.post_id },
              far.token,
            )
          ).status(),
        { timeout: 30_000 },
      )
      .toBe(200);
    await expect.poll(threadHasReply, { timeout: 30_000 }).toBe(true);
    expect(await applicationState()).toBe("withdrawn");
  } finally {
    admin.cleanup();
    cleanupCastCases(cast);
    if (org !== undefined) cleanupOutbox(org.domain, "usa1");
    cast.cleanup();
    if (org !== undefined) {
      cleanupOrg(org.domain, "usa1");
      await deleteOrgVerificationRecord(org.domain);
    }
  }
});

test("guards the account decisions by permission, shape, and state", async ({
  request,
}) => {
  const cast = new Cast(request);
  const admin = new AdminModerationAPI(request);
  try {
    const user = await cast.user("sgp", "Guarded Account");
    const suspender = admin.moderator(["admin:suspend_accounts"]);
    const others = [
      admin.moderator(["admin:view_moderation"]),
      admin.moderator(["admin:moderate_content"]),
      admin.moderator(["admin:delete_content"]),
    ];
    const found = await admin.openCase(user.handle, suspender);
    const version = () => admin.version(found.case_id, suspender);

    const operations: { operation: ModerationOperation; reasoned: boolean }[] =
      [
        { operation: "suspend-account", reasoned: true },
        { operation: "reinstate-account", reasoned: false },
      ];
    for (const { operation, reasoned } of operations) {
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
        for (const other of others) {
          await expectProblem(
            await admin.raw(operation, current, other.token),
            403,
            AdminPermissionRequiredError.type,
          );
        }
        await expectProblem(
          await admin.rawJSON(operation, "{", suspender.token),
          400,
          InvalidJSONError.type,
        );
        const invalid = await admin.raw(
          operation,
          { case_id: "one", version: 0, internal_note: " " },
          suspender.token,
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
          await admin.raw(operation, body(missingCaseID, 1), suspender.token),
          404,
          ModerationCaseNotFoundError.type,
        );
        await expectProblem(
          await admin.raw(
            operation,
            body(found.case_id, current.version + 1),
            suspender.token,
          ),
          409,
          ModerationCaseVersionConflictError.type,
        );
      });
    }

    // An active account has nothing to reinstate, a suspended one nothing to
    // suspend again.
    await expectProblem(
      await admin.reinstate(
        { case_id: found.case_id, version: await version() },
        suspender.token,
      ),
      409,
      ModerationStateConflictError.type,
    );
    await expectDecided(
      await admin.suspend(
        {
          case_id: found.case_id,
          version: await version(),
          reason_code: "V102",
        },
        suspender.token,
      ),
    );
    await expectProblem(
      await admin.suspend(
        {
          case_id: found.case_id,
          version: await version(),
          reason_code: "V102",
        },
        suspender.token,
      ),
      409,
      ModerationStateConflictError.type,
    );
    await expectDecided(
      await admin.reinstate(
        { case_id: found.case_id, version: await version() },
        suspender.token,
      ),
    );
  } finally {
    admin.cleanup();
    cleanupCastCases(cast);
    cast.cleanup();
  }
});
