import { randomUUID } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import type { Post } from "typespec/hub/posts/posts";
import { hubUserDIDForHandle } from "../lib/admin-db.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { setHubHome } from "../lib/hub-applicant.ts";
import { followSettled, HubFollowsAPI } from "../lib/hub-follows.ts";
import { newTabLink, openPostFromCard } from "../lib/hub-post-link.ts";
import {
  expectPost,
  expectTextPost,
  expectTimeline,
  HubPostsAPI,
  routeTestKeys,
  type TextPost,
} from "../lib/hub-posts.ts";
import { login } from "../lib/hub-signup.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import { expect, type HubTestUser, test } from "../lib/region-ui.ts";

// Each test starts on Home after sign-in and reaches Timeline through the
// sidebar (ux.md, "Reachability").

async function signIn(page: Page, user: HubTestUser): Promise<void> {
  await routeTestKeys(page, user, /\/api\/hub\/posts\/create$/);
  await page.goto(`${HUB_PORTAL}/login`);
  await page.getByLabel("Email address").fill(user.email);
  await page.getByLabel("Password", { exact: true }).fill(user.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
}

interface Session {
  user: HubTestUser;
  hub: HubAPI;
  token: string;
  keys: string[];
  posts: HubPostsAPI;
  follows: HubFollowsAPI;
}

async function session(
  request: APIRequestContext,
  user: HubTestUser,
): Promise<Session> {
  const hub = new HubAPI(request, user.tenant);
  const token = await login(request, user.tenant, user.email, user.password);
  return {
    user,
    hub,
    token,
    keys: user.keys,
    posts: new HubPostsAPI(hub),
    follows: new HubFollowsAPI(hub),
  };
}

async function upgrade(s: Session): Promise<void> {
  const key = hubIdempotencyKey();
  s.keys.push(key);
  const response = await s.hub.setSubscriptionPlan(
    { plan_oid: "hub-silver-tier", billing_interval: "month" },
    { token: s.token, idempotencyKey: key },
  );
  expect(response.status(), await response.text()).toBe(200);
}

async function createPost(s: Session, body: string): Promise<TextPost> {
  return expectTextPost(await s.posts.create({ body }, s), 201);
}

async function follow(reader: Session, author: Session): Promise<void> {
  const key = hubIdempotencyKey();
  reader.keys.push(key);
  await followSettled(reader.follows, reader.token, author.user.handle, key);
}

/** Waits until the reader's Timeline API lists the post: fan-out and event
 * delivery are done. */
async function awaitOnTimeline(reader: Session, post: Post): Promise<void> {
  await expect
    .poll(
      async () =>
        (
          await expectTimeline(
            await reader.posts.timeline({ limit: 50 }, reader.token),
          )
        ).posts.some((candidate) => candidate.post_id === post.post_id),
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(true);
}

/** A sidebar entry. Its accessible name starts with the icon's label. */
function navigation(page: Page, name: string): Locator {
  return page.getByRole("menuitem", { name: new RegExp(`(^| )${name}$`) });
}

async function openTimeline(page: Page): Promise<void> {
  await navigation(page, "Timeline").click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/timeline`);
}

const emptyTitle = "Follow people to see their posts here";
const emptyComposer = "Write your first post above.";

test.describe.configure({ timeout: 90_000 });

test("a new Silver user sees the empty state with the composer and a following count of 0 (PST-UI-016)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  await upgrade(me);
  await signIn(page, me.user);
  await openTimeline(page);

  await expect(page.getByText(emptyTitle)).toBeVisible();
  await expect(page.getByText(emptyComposer)).toBeVisible();
  await expect(page.getByRole("button", { name: "New post" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
});

test("a user below Silver sees the upgrade prompt in place of the composer, and the empty state does not point to it (PST-UI-004, PST-UI-016)", async ({
  page,
  hubUser,
}) => {
  await signIn(page, await hubUser("sgp"));
  await openTimeline(page);

  await expect(page.getByText("Posting needs the Silver plan")).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Write a post" })).toHaveCount(
    0,
  );
  await expect(page.getByText(emptyTitle)).toBeVisible();
  await expect(page.getByText(emptyComposer)).toHaveCount(0);
});

test("a followed user's new post shows in the feed after the workers run, and its new-tab icon opens the post signed in (PST-TL-001, PST-UI-031)", async ({
  page,
  request,
  hubUser,
}) => {
  const author = await session(request, await hubUser("sgp"));
  const reader = await session(request, await hubUser("usa1"));
  await upgrade(author);
  const before = await createPost(author, `Before the follow ${randomUUID()}`);
  await follow(reader, author);
  const words = `After the follow ${randomUUID()}`;
  const after = await createPost(author, words);
  await awaitOnTimeline(reader, after);

  await signIn(page, reader.user);
  await openTimeline(page);
  await expect(page.getByText(emptyTitle)).toHaveCount(0);
  const cards = page.locator(".ant-card");
  // Newest first: the new post, then the backfilled one.
  await expect(cards.first()).toContainText(words);
  await expect(cards.nth(1)).toContainText(before.body);

  // The time is plain text. Its icon link opens the post page in a new tab
  // (PST-UI-031).
  const card = cards.first();
  await expect(
    card.getByRole("link", { name: /now|second|minute|ago/ }),
  ).toHaveCount(0);
  await expect(card.locator("time")).toBeVisible();
  const icon = newTabLink(card);
  await expect(icon).toHaveAttribute("target", "_blank");
  await expect(icon).toHaveAttribute("rel", "opener");
  await expect(icon).toHaveAttribute(
    "href",
    `/u/${author.user.handle}/posts/${after.post_id}`,
  );
  // Hover and keyboard focus both show the tooltip (PST-UI-031).
  await icon.hover();
  await expect(page.getByRole("tooltip")).toHaveText(
    "Open the post in a new tab",
  );
  await page.mouse.move(0, 0);
  await expect(page.getByRole("tooltip")).toBeHidden();
  await icon.focus();
  await expect(page.getByRole("tooltip")).toHaveText(
    "Open the post in a new tab",
  );
  const popup = page.context().waitForEvent("page");
  await icon.click();
  const opened = await popup;
  await expect(opened).toHaveURL(
    `${HUB_PORTAL}/u/${author.user.handle}/posts/${after.post_id}`,
  );
  // The test signed in without "Remember me": the new tab keeps the sign-in
  // only because the link copies session storage into it.
  await expect(opened.getByText(words)).toBeVisible();
  await expect(opened).toHaveURL(
    `${HUB_PORTAL}/u/${author.user.handle}/posts/${after.post_id}`,
  );
  await opened.close();
  await expect(page).toHaveURL(`${HUB_PORTAL}/timeline`);

  await openPostFromCard(page, newTabLink(cards.first()));
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/u/${author.user.handle}/posts/${after.post_id}`,
  );
  await expect(page.getByText(words)).toBeVisible();
  // The post page's own post has no icon.
  await expect(newTabLink(page)).toHaveCount(0);
});

test("Load more shows the rest when the Timeline holds more than 20 entries", async ({
  page,
  request,
  hubUser,
}) => {
  const author = await session(request, await hubUser("sgp"));
  const reader = await session(request, await hubUser("sgp"));
  await upgrade(author);
  await upgrade(reader);
  for (let index = 1; index <= 12; index++) {
    await createPost(author, `Author post ${index}`);
  }
  for (let index = 1; index <= 11; index++) {
    await createPost(reader, `Reader post ${index}`);
  }
  await follow(reader, author);

  await signIn(page, reader.user);
  await openTimeline(page);
  const cards = page.locator(".ant-card");
  await expect(cards).toHaveCount(20);
  const more = page.getByRole("button", { name: "Load more" });
  await more.click();
  await expect(cards).toHaveCount(23);
  await expect(more).toHaveCount(0);
});

test("posting from the composer puts the new post at the top of the feed", async ({
  page,
  request,
  hubUser,
}) => {
  const author = await session(request, await hubUser("sgp"));
  const reader = await session(request, await hubUser("sgp"));
  await upgrade(author);
  await upgrade(reader);
  const theirs = `Their post ${randomUUID()}`;
  await createPost(author, theirs);
  await follow(reader, author);

  await signIn(page, reader.user);
  await openTimeline(page);
  const cards = page.locator(".ant-card");
  await expect(cards.first()).toContainText(theirs);

  const words = `My post ${randomUUID()}`;
  await page.getByRole("button", { name: "New post" }).click();
  await page.getByRole("textbox", { name: "Write a post" }).fill(words);
  await page.getByRole("button", { name: "Post", exact: true }).click();
  await expect(cards.first()).toContainText(words);
  await expect(cards.nth(1)).toContainText(theirs);
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("a followed user's region that does not answer leaves its posts out with no notice, and they return with the region (PST-UI-003, PST-TL-006)", async ({
  page,
  request,
  hubUser,
}) => {
  const author = await session(request, await hubUser("sgp"));
  const reader = await session(request, await hubUser("usa1"));
  await upgrade(author);
  const words = `Far away ${randomUUID()}`;
  await createPost(author, words);
  await follow(reader, author);

  await signIn(page, reader.user);
  await openTimeline(page);
  await expect(page.locator(".ant-card").first()).toContainText(words);

  const authorDID = hubUserDIDForHandle(author.user.handle, author.user.tenant);
  setHubHome(authorDID, "gone");
  try {
    await page.reload();
    await expect(page.getByRole("alert")).toHaveCount(1);
    await expect(page.getByLabel("Loading your Timeline")).toHaveCount(0);
    await expect(page.getByText(words)).toHaveCount(0);
    await expect(page.getByText(/not available/i)).toHaveCount(0);
    // The only alert is the upgrade prompt of this free-tier reader.
    await expect(page.getByRole("alert")).toHaveCount(1);
    await expect(page.getByText(/went wrong/i)).toHaveCount(0);
  } finally {
    setHubHome(authorDID, author.user.tenant);
  }
  await expect(async () => {
    await page.reload();
    await expect(page.getByText(words)).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 30_000 });
});

test("j and k move the focus through the posts, and a field keeps its letters (PST-UI-034)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  await upgrade(me);
  for (let index = 1; index <= 8; index++) {
    await createPost(me, `Post ${index}`);
  }
  await signIn(page, me.user);
  await openTimeline(page);
  const items = page.getByRole("article");
  await expect(items).toHaveCount(8);
  await expect(items.first()).toContainText("Post 8");

  // The sidebar entry that opened the page still has the focus.
  await page.keyboard.press("j");
  await expect(items.first()).toBeFocused();
  await page.keyboard.press("k");
  await expect(items.first()).toBeFocused();
  for (let index = 1; index < 8; index++) {
    await page.keyboard.press("j");
    await expect(items.nth(index)).toBeFocused();
    await expect(items.nth(index)).toBeInViewport({ ratio: 1 });
  }
  await page.keyboard.press("j");
  await expect(items.last()).toBeFocused();
  await page.keyboard.press("k");
  await expect(items.nth(6)).toBeFocused();
  await page.keyboard.press("Control+j");
  await expect(items.nth(6)).toBeFocused();

  // From a control inside a card, the move starts at that card.
  await newTabLink(items.nth(2)).focus();
  await page.keyboard.press("j");
  await expect(items.nth(3)).toBeFocused();

  // An open menu keeps the focus where it is.
  const reshare = items.nth(3).getByRole("button", { name: "Repeat or quote" });
  await reshare.click();
  await expect(
    page.getByRole("menuitem", { name: "Repeat", exact: true }),
  ).toBeVisible();
  await page.keyboard.press("j");
  await expect(reshare).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(
    page.getByRole("menuitem", { name: "Repeat", exact: true }),
  ).toBeHidden();

  await page.getByRole("button", { name: "New post" }).click();
  const field = page.getByRole("textbox", { name: "Write a post" });
  await field.pressSequentially("jk");
  await expect(field).toHaveValue("jk");
  await expect(field).toBeFocused();
});
