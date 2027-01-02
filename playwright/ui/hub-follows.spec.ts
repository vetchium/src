import { randomUUID } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import type { Post } from "typespec/hub/posts/posts";
import type { Reply } from "typespec/hub/posts/replies";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import {
  expectFollowing,
  expectState,
  HubFollowsAPI,
} from "../lib/hub-follows.ts";
import { newTabLink, openPostFromCard } from "../lib/hub-post-link.ts";
import { chooseMenuItem, expectMenuItem } from "../lib/hub-post-menu.ts";
import {
  expectPost,
  expectReply,
  expectTextPost,
  HubPostsAPI,
  HubRepliesAPI,
  routeTestKeys,
  type TextPost,
} from "../lib/hub-posts.ts";
import { login } from "../lib/hub-signup.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import { expect, type HubTestUser, test } from "../lib/region-ui.ts";

const blockedLine = "You can't follow, reply to, or quote this user";

async function signIn(page: Page, user: HubTestUser): Promise<void> {
  await routeTestKeys(
    page,
    user,
    /\/api\/hub\/(posts\/(create|create-quote|reply)|follows\/follow)$/,
  );
  await page.goto(`${HUB_PORTAL}/login`);
  await page.getByLabel("Email address").fill(user.email);
  await page.getByLabel("Password", { exact: true }).fill(user.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
}

interface Session {
  user: HubTestUser;
  token: string;
  hub: HubAPI;
  follows: HubFollowsAPI;
  blocks: HubBlocksAPI;
  posts: HubPostsAPI;
  replies: HubRepliesAPI;
}

async function session(
  request: APIRequestContext,
  user: HubTestUser,
): Promise<Session> {
  const hub = new HubAPI(request, user.tenant);
  return {
    user,
    token: await login(request, user.tenant, user.email, user.password),
    hub,
    follows: new HubFollowsAPI(hub),
    blocks: new HubBlocksAPI(hub),
    posts: new HubPostsAPI(hub),
    replies: new HubRepliesAPI(hub),
  };
}

async function upgrade(s: Session): Promise<void> {
  const key = hubIdempotencyKey();
  s.user.keys.push(key);
  const response = await s.hub.setSubscriptionPlan(
    { plan_oid: "hub-silver-tier", billing_interval: "month" },
    { token: s.token, idempotencyKey: key },
  );
  expect(response.status(), await response.text()).toBe(200);
}

async function createPost(s: Session, body: string): Promise<TextPost> {
  const key = hubIdempotencyKey();
  s.user.keys.push(key);
  return expectTextPost(
    await s.posts.create({ body }, { token: s.token, keys: s.user.keys }, key),
    201,
  );
}

async function replyTo(
  s: Session,
  post: Post,
  body: string,
  parent?: string,
): Promise<Reply> {
  const key = hubIdempotencyKey();
  s.user.keys.push(key);
  return expectReply(
    await s.replies.reply(
      {
        owner: post.owner.handle,
        post_id: post.post_id,
        body,
        ...(parent === undefined ? {} : { parent_reply_id: parent }),
      },
      s.token,
      key,
    ),
    200,
  );
}

async function follow(from: Session, to: Session): Promise<void> {
  const key = hubIdempotencyKey();
  from.user.keys.push(key);
  const response = await from.follows.follow(
    { user: to.user.handle },
    from.token,
    key,
  );
  expect(response.status(), await response.text()).toBe(204);
  await expectFollowing(from.follows, from.token, to.user.handle);
}

/** The block reaches the other user's tenant by event. */
async function expectBlockedBy(from: Session, by: Session): Promise<void> {
  await expect
    .poll(
      async () =>
        (
          await expectState(
            await from.follows.state({ user: by.user.handle }, from.token),
          )
        ).blocked_by_them,
      { timeout: 30_000, intervals: [250] },
    )
    .toBe(true);
}

async function awaitReplies(
  s: Session,
  post: Post,
  count: number,
): Promise<void> {
  await expect
    .poll(
      async () =>
        (
          await expectPost(
            await s.posts.get(
              { owner: post.owner.handle, post_id: post.post_id },
              s.token,
            ),
            200,
          )
        ).reply_count,
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(count);
}

function followButton(page: Page): Locator {
  return page.getByRole("button", { name: "Follow", exact: true });
}

function unfollowButton(page: Page): Locator {
  return page.getByRole("button", { name: "Unfollow", exact: true });
}

function menuButton(page: Page): Locator {
  return page.getByRole("button", { name: "User actions" });
}

async function openProfile(page: Page, user: HubTestUser): Promise<void> {
  await page.goto(`${HUB_PORTAL}/u/${user.handle}`);
  await expect(menuButton(page)).toBeVisible();
}

/** Nothing may spill past the viewport (390px width). */
async function expectNoHorizontalScroll(page: Page): Promise<void> {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

function navigation(page: Page, name: string): Locator {
  return page.getByRole("menuitem", { name: new RegExp(`(^| )${name}$`) });
}

test.describe.configure({ timeout: 90_000 });

test("a user follows from a profile reached through Timeline, sees the range, and unfollows from Following (PST-UI-008, PST-UI-011, PST-UI-015)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  await upgrade(me);
  const other = await session(request, await hubUser("sgp"));
  const post = await createPost(me, `Follow journey ${randomUUID()}`);
  await replyTo(other, post, `Hello ${randomUUID()}`);
  await awaitReplies(me, post, 1);
  await signIn(page, me.user);

  await navigation(page, "Timeline").click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/timeline`);
  // The new-tab icon opens the post's page; the reply count is not a control.
  await openPostFromCard(
    page,
    newTabLink(
      page.locator(".ant-card").filter({ hasText: post.body }).first(),
    ),
  );
  await expect(page).toHaveURL(new RegExp(`/posts/${post.post_id}$`));
  await page.getByRole("link", { name: other.user.displayName }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/u/${other.user.handle}`);
  await expect(page.getByText("No followers")).toBeVisible();

  await followButton(page).click();
  await expect(
    page.getByText(`You follow @${other.user.handle}.`),
  ).toBeVisible();
  await expect(unfollowButton(page)).toBeVisible();
  await expect(followButton(page)).toHaveCount(0);
  // The count worker applies the follower count a moment later, and the page
  // reads it once (PST-FOL-010).
  await expect(async () => {
    await page.reload();
    await expect(page.getByText("1–9 followers")).toBeVisible({
      timeout: 2_000,
    });
  }).toPass({ timeout: 30_000 });

  // The own profile counts the follow and lists it on its Following tab; the
  // sidebar keeps Timeline selected there.
  await navigation(page, "Home").click();
  await page.getByRole("button", { name: "Hide setup" }).click();
  await page.getByRole("link", { name: "View as others see it" }).click();
  await page.getByRole("link", { name: "1 following" }).click();
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/u/${me.user.handle}?tab=following`,
  );
  await expect(page.getByRole("tab", { name: "Following" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(navigation(page, "Timeline")).toHaveClass(
    /ant-menu-item-selected/,
  );
  await expect(
    page.getByRole("link", { name: `@${other.user.handle}` }),
  ).toBeVisible();

  await page
    .getByRole("button", { name: `Unfollow @${other.user.handle}` })
    .click();
  await expect(
    page.getByText(`You no longer follow @${other.user.handle}.`),
  ).toBeVisible();
  await expect(page.getByText("You don't follow anyone yet")).toBeVisible();
  expect(
    (
      await expectState(
        await me.follows.state({ user: other.user.handle }, me.token),
      )
    ).follow,
  ).toBe("none");
});

test("Follow on a muted user asks first, and cancelling follows nobody (PST-UI-011)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  const muted = await me.blocks.mute({ user: other.user.handle }, me.token);
  expect(muted.status()).toBe(204);
  await signIn(page, me.user);
  await openProfile(page, other.user);
  // The profile of a muted user says so next to Follow.
  await expect(page.getByText("Muted", { exact: true })).toBeVisible();

  await followButton(page).click();
  const dialog = page.getByRole("dialog", {
    name: `Follow @${other.user.handle} and unmute?`,
  });
  await expect(dialog).toContainText("Following them also unmutes them.");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(followButton(page)).toBeVisible();
  expect(
    await expectState(
      await me.follows.state({ user: other.user.handle }, me.token),
    ),
  ).toMatchObject({ follow: "none", muted: true });

  await followButton(page).click();
  await dialog.getByRole("button", { name: "Follow and unmute" }).click();
  await expect(unfollowButton(page)).toBeVisible();
  await expect(page.getByText("Muted", { exact: true })).toHaveCount(0);
  await expectFollowing(me.follows, me.token, other.user.handle);
  expect(
    await expectState(
      await me.follows.state({ user: other.user.handle }, me.token),
    ),
  ).toMatchObject({ follow: "following", muted: false });
});

test("Mute while following asks first, and the mute ends the follow (PST-UI-014)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await follow(me, other);
  await signIn(page, me.user);
  await openProfile(page, other.user);
  await expect(unfollowButton(page)).toBeVisible();

  await menuButton(page).click();
  await page.getByRole("menuitem", { name: "Mute", exact: true }).click();
  const dialog = page.getByRole("dialog", {
    name: `Mute @${other.user.handle}?`,
  });
  await expect(dialog).toContainText("A mute ends your follow");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(unfollowButton(page)).toBeVisible();

  await menuButton(page).click();
  await page.getByRole("menuitem", { name: "Mute", exact: true }).click();
  await dialog.getByRole("button", { name: "Mute" }).click();
  await expect(
    page.getByText(`You muted @${other.user.handle}.`),
  ).toBeVisible();
  await expect(followButton(page)).toBeVisible();
  expect(
    await expectState(
      await me.follows.state({ user: other.user.handle }, me.token),
    ),
  ).toMatchObject({ follow: "none", muted: true });
});

test("the Block dialog says a block ends follows both ways (PST-UI-014)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await follow(me, other);
  await signIn(page, me.user);
  await openProfile(page, other.user);

  await menuButton(page).click();
  await page.getByRole("menuitem", { name: "Block", exact: true }).click();
  const dialog = page.getByRole("dialog", {
    name: `Block @${other.user.handle}?`,
  });
  await expect(dialog).toContainText("The block ends follows both ways.");
  await dialog.getByRole("button", { name: "Block" }).click();
  await expect(
    page.getByText(`You blocked @${other.user.handle}.`),
  ).toBeVisible();
  // The follow ended, and Follow is disabled with the reason.
  await expect(page.getByText("You blocked this user")).toBeVisible();
  expect(
    (
      await expectState(
        await me.follows.state({ user: other.user.handle }, me.token),
      )
    ).follow,
  ).toBe("none");
});

test("a user who blocked the other is told, cannot follow, and unblocks from the profile (PST-UI-013)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  const blocked = await me.blocks.block({ user: other.user.handle }, me.token);
  expect(blocked.status()).toBe(204);
  await signIn(page, me.user);
  await openProfile(page, other.user);

  await expect(followButton(page)).toBeDisabled();
  await expect(
    page.getByText("You blocked this user. Unblock to follow."),
  ).toBeVisible();
  await page.getByRole("button", { name: "Unblock", exact: true }).click();
  await expect(
    page.getByText(`You unblocked @${other.user.handle}.`),
  ).toBeVisible();
  await expect(followButton(page)).toBeEnabled();
  await expect(
    page.getByText("You blocked this user. Unblock to follow."),
  ).toHaveCount(0);
});

test("a blocked user is told on the profile, the post page, and the thread, with no Follow, Quote, or composer (PST-UI-010, PST-UI-012)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Blocked page ${randomUUID()}`);
  const blocked = await owner.blocks.block(
    { user: me.user.handle },
    owner.token,
  );
  expect(blocked.status()).toBe(204);
  await expectBlockedBy(me, owner);
  await signIn(page, me.user);

  await openProfile(page, owner.user);
  await expect(page.getByText(blockedLine)).toBeVisible();
  await expect(followButton(page)).toHaveCount(0);
  await expect(unfollowButton(page)).toHaveCount(0);

  await page.goto(`${HUB_PORTAL}/u/${owner.user.handle}/posts/${post.post_id}`);
  await expect(page.getByText(blockedLine)).toBeVisible();
  await expect(page.locator("#reply-body-post")).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Repeat or quote" }),
  ).toBeDisabled();
  await expect(
    page.getByRole("button", { name: "Reply to this post" }),
  ).toBeDisabled();
});

test("a thread shows the line in place of a sub-reply composer and Edit below a reply whose author blocked the viewer (PST-UI-012)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const author = await session(request, await hubUser("sgp"));
  const post = await createPost(owner, `Thread of blocks ${randomUUID()}`);
  const topWords = `Top ${randomUUID()}`;
  const top = await replyTo(author, post, topWords);
  const subWords = `Sub ${randomUUID()}`;
  const mine = await replyTo(me, post, subWords, top.reply_id);
  const third = await session(request, await hubUser("sgp"));
  const thirdWords = `Third ${randomUUID()}`;
  const thirdSub = await replyTo(third, post, thirdWords, top.reply_id);
  await awaitReplies(owner, post, 3);
  const blocked = await author.blocks.block(
    { user: me.user.handle },
    author.token,
  );
  expect(blocked.status()).toBe(204);
  await expectBlockedBy(me, author);
  await signIn(page, me.user);
  await page.goto(`${HUB_PORTAL}/u/${owner.user.handle}/posts/${post.post_id}`);

  // The post owner did not block the viewer: the composer shows.
  await expect(page.locator("#reply-body-post")).toBeVisible();
  const card = page.locator(".ant-card").filter({ hasText: topWords }).first();
  await expect(card.getByText(blockedLine).first()).toBeVisible();
  await expect(card.getByRole("button", { name: /^Reply to / })).toHaveCount(0);
  await expect(card.getByText(subWords)).toBeVisible();
  const myReply = page.locator(`#reply-${mine.reply_id}`);
  await expectMenuItem(myReply, "Reply actions", "Edit", false);
  await expect(card.getByText(blockedLine)).toHaveCount(2);
  // The viewer may still remove the reply.
  await expectMenuItem(myReply, "Reply actions", "Remove", true);
  // A third user's sub-reply under the blocker's reply has no Reply, and the
  // line stays out because its own author did not block the viewer.
  const thirdCard = page.locator(`#reply-${thirdSub.reply_id}`);
  await expect(thirdCard.getByText(thirdWords)).toBeVisible();
  await expect(thirdCard.getByText(blockedLine)).toHaveCount(0);
  await expect(
    thirdCard.getByRole("button", { name: /^Reply to / }),
  ).toHaveCount(0);
});

test("a follow answered with 202 shows Follow pending (PST-UI-011)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  let sent = false;
  await page.route("**/api/hub/follows/follow", (route) => {
    sent = true;
    return route.fulfill({
      status: 202,
      contentType: "application/json",
      headers: { "Cache-Control": "no-store" },
      body: JSON.stringify({ operation_id: randomUUID() }),
    });
  });
  await page.route("**/api/hub/relationships/state", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        follow: sent ? "pending" : "none",
        blocked: false,
        muted: false,
        blocked_by_them: false,
      }),
    }),
  );
  await openProfile(page, other.user);

  await followButton(page).click();
  await expect(page.getByText("Follow pending", { exact: true })).toBeVisible();
  await expect(
    page.getByText(
      `Your follow completes when @${other.user.handle}'s region answers.`,
    ),
  ).toBeVisible();
  await expect(unfollowButton(page)).toBeVisible();
  await expect(followButton(page)).toHaveCount(0);
});

test("Follow, Unfollow, and Follow again on one page sends a new Idempotency-Key (PST-UI-011)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  let follow = "none";
  const followKeys: string[] = [];
  await page.route("**/api/hub/follows/follow", (route) => {
    followKeys.push(route.request().headers()["idempotency-key"] ?? "");
    follow = "pending";
    return route.fulfill({
      status: 202,
      contentType: "application/json",
      headers: { "Cache-Control": "no-store" },
      body: JSON.stringify({ operation_id: randomUUID() }),
    });
  });
  await page.route("**/api/hub/follows/unfollow", (route) => {
    follow = "none";
    return route.fulfill({ status: 204 });
  });
  await page.route("**/api/hub/relationships/state", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        follow,
        blocked: false,
        muted: false,
        blocked_by_them: false,
      }),
    }),
  );
  await openProfile(page, other.user);

  await followButton(page).click();
  await expect(page.getByText("Follow pending", { exact: true })).toBeVisible();
  await unfollowButton(page).click();
  await expect(followButton(page)).toBeVisible();
  await followButton(page).click();
  await expect(page.getByText("Follow pending", { exact: true })).toBeVisible();

  expect(followKeys).toHaveLength(2);
  expect(followKeys[1]).not.toBe(followKeys[0]);
});

test("the profile header and the Following list fit a 390px screen", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await follow(me, other);
  await page.setViewportSize({ width: 390, height: 844 });
  await signIn(page, me.user);

  await openProfile(page, other.user);
  await expect(unfollowButton(page)).toBeVisible();
  await expectNoHorizontalScroll(page);
  const box = await unfollowButton(page).boundingBox();
  expect(box).not.toBeNull();
  expect((box?.x ?? 0) + (box?.width ?? 0)).toBeLessThanOrEqual(390);

  await page.goto(`${HUB_PORTAL}/u/${me.user.handle}?tab=following`);
  await expect(
    page.getByRole("link", { name: `@${other.user.handle}` }),
  ).toBeVisible();
  await expectNoHorizontalScroll(page);
  const row = await page
    .getByRole("button", { name: `Unfollow @${other.user.handle}` })
    .boundingBox();
  expect(row).not.toBeNull();
  expect((row?.x ?? 0) + (row?.width ?? 0)).toBeLessThanOrEqual(390);
});

test("a follow refused for a problem names it, and the profile stays when its region does not answer", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  let sent = false;
  await page.route("**/api/hub/follows/follow", (route) => {
    sent = true;
    return route.fulfill({
      status: 503,
      contentType: "application/problem+json",
      body: JSON.stringify({
        type: "vetchium-problem-details/hub-follow-unavailable",
        title: "Follow unavailable",
        status: 503,
        detail: "The region of this user did not answer. Try again later",
      }),
    });
  });
  // The failed follow refreshes the profile, and that read fails too.
  await page.route("**/api/hub/profile/read", (route) =>
    sent
      ? route.fulfill({
          status: 503,
          contentType: "application/problem+json",
          body: JSON.stringify({
            type: "vetchium-problem-details/profile-unavailable",
            title: "Profile unavailable",
            status: 503,
            detail: "The region of this profile did not answer",
          }),
        })
      : route.fallback(),
  );
  await openProfile(page, other.user);

  await followButton(page).click();
  await expect(
    page.getByText("The region of this user did not answer. Try again later."),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { level: 1, name: other.user.displayName }),
  ).toBeVisible();
  await expect(followButton(page)).toBeVisible();
});

test("Following offers the way to follow someone when it is empty", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  await page.goto(`${HUB_PORTAL}/u/${me.user.handle}?tab=following`);
  await expect(
    page.getByText(
      "You don't follow anyone yet. Open a profile from a post or reply and choose Follow.",
    ),
  ).toBeVisible();
});

test("a pending follow in the Following list says what happens next", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  await page.route("**/api/hub/follows/list", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        users: [
          {
            handle: other.user.handle,
            state: "pending",
            followed_at: new Date().toISOString(),
          },
        ],
        following_count: 1,
      }),
    }),
  );
  await page.goto(`${HUB_PORTAL}/u/${me.user.handle}?tab=following`);
  await expect(page.getByText("Follow pending", { exact: true })).toBeVisible();
  await expect(
    page.getByText(
      `Your follow completes when @${other.user.handle}'s region answers.`,
    ),
  ).toBeVisible();
});

test("a refused follow starts the next follow with a new Idempotency-Key, and a network error keeps the key (PST-UI-011)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  const keys: string[] = [];
  const answers = ["refused", "network", "network-retry", "limit", "done"];
  await page.route("**/api/hub/follows/follow", (route) => {
    keys.push(route.request().headers()["idempotency-key"] ?? "");
    const answer = answers[keys.length - 1];
    if (answer === "refused") {
      return route.fulfill({
        status: 403,
        contentType: "application/problem+json",
        body: JSON.stringify({
          type: "vetchium-problem-details/hub-follow-refused",
          title: "You can't follow this user",
          status: 403,
          detail: "This user does not accept your follow",
        }),
      });
    }
    if (answer === "network" || answer === "network-retry") {
      return route.abort("failed");
    }
    if (answer === "limit") {
      return route.fulfill({
        status: 429,
        contentType: "application/problem+json",
        body: JSON.stringify({
          type: "vetchium-problem-details/hub-follow-limit-reached",
          title: "Follow limit reached",
          status: 429,
          detail:
            "You follow the most users allowed, or followed too many today",
          limit: "daily",
        }),
      });
    }
    return route.fulfill({ status: 204 });
  });
  await page.route("**/api/hub/relationships/state", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        follow: "none",
        blocked: false,
        muted: false,
        blocked_by_them: false,
      }),
    }),
  );
  await openProfile(page, other.user);

  // The refusal is stored under its key: the next follow needs a new one.
  await followButton(page).click();
  await expect(
    page.getByText("You can't follow, reply to, or quote this user"),
  ).toBeVisible();
  // A network error is not an answer: the retry repeats the key. A click while
  // a follow is in flight does nothing, so each one waits for the button: its
  // name is "Follow" again only when it stops loading.
  await followButton(page).click();
  await expect.poll(() => keys.length).toBe(2);
  await expect(followButton(page)).toBeVisible();
  await followButton(page).click();
  await expect.poll(() => keys.length).toBe(3);
  await expect(followButton(page)).toBeVisible();
  expect(keys[1]).not.toBe(keys[0]);
  expect(keys[2]).toBe(keys[1]);
  // The limit names its figure and also ends the key.
  await followButton(page).click();
  await expect(
    page.getByText(
      "You followed 200 users in the last 24 hours, the most allowed. Try again later.",
    ),
  ).toBeVisible();
  await followButton(page).click();
  await expect.poll(() => keys.length).toBe(5);
  expect(keys[3]).toBe(keys[2]);
  expect(keys[4]).not.toBe(keys[3]);
});

test("the follow limit says 5,000 users when the cap is reached", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  await page.route("**/api/hub/follows/follow", (route) =>
    route.fulfill({
      status: 429,
      contentType: "application/problem+json",
      body: JSON.stringify({
        type: "vetchium-problem-details/hub-follow-limit-reached",
        title: "Follow limit reached",
        status: 429,
        detail: "You follow the most users allowed, or followed too many today",
        limit: "following",
      }),
    }),
  );
  await openProfile(page, other.user);
  await followButton(page).click();
  await expect(
    page.getByText(
      "You follow 5,000 users, the most allowed. Unfollow someone to follow a new user.",
    ),
  ).toBeVisible();
});

test("the profile menu opens and chooses an item by keyboard and by mouse", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  await openProfile(page, other.user);

  // Enter opens the menu with its first item focused; Arrow Down moves to
  // Mute and Enter chooses it.
  await menuButton(page).focus();
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("menuitem", { name: "Block", exact: true }),
  ).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(
    page.getByRole("menuitem", { name: "Mute", exact: true }),
  ).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(
    page.getByText(`You muted @${other.user.handle}.`),
  ).toBeVisible();
  await expect(page.getByText("Muted", { exact: true })).toBeVisible();

  await menuButton(page).click();
  await page.getByRole("menuitem", { name: "Unmute", exact: true }).click();
  await expect(
    page.getByText(`You unmuted @${other.user.handle}.`),
  ).toBeVisible();
  await expect(page.getByText("Muted", { exact: true })).toHaveCount(0);
});

test("a profile opened from the middle of the Timeline starts at its top, and Back keeps the Timeline position", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await upgrade(other);
  for (let index = 0; index < 12; index++) {
    await createPost(other, `Scroll journey ${index} ${randomUUID()}`);
  }
  await follow(me, other);
  await signIn(page, me.user);
  await page.goto(`${HUB_PORTAL}/timeline`);
  const authors = page.getByRole("link", { name: other.user.displayName });
  await expect(authors.first()).toBeVisible();
  await expect(authors).toHaveCount(12);

  await authors.last().scrollIntoViewIfNeeded();
  const timelineOffset = await page.evaluate(() => window.scrollY);
  expect(timelineOffset).toBeGreaterThan(200);
  await authors.last().click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/u/${other.user.handle}`);
  await expect(unfollowButton(page)).toBeInViewport();
  expect(await page.evaluate(() => window.scrollY)).toBe(0);

  await page.goBack();
  await expect(page).toHaveURL(`${HUB_PORTAL}/timeline`);
  await expect
    .poll(() => page.evaluate(() => window.scrollY))
    .toBeGreaterThan(200);
});
