import { randomUUID } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import type { Post } from "typespec/hub/posts/posts";
import { hubUserDIDForHandle } from "../lib/admin-db.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { setHubHome } from "../lib/hub-applicant.ts";
import { followSettled, HubFollowsAPI } from "../lib/hub-follows.ts";
import {
  expectPost,
  expectTimeline,
  HubPostsAPI,
  routeTestKeys,
} from "../lib/hub-posts.ts";
import { login } from "../lib/hub-signup.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import {
  chooseRegion,
  expect,
  type HubTestUser,
  test,
} from "../lib/region-ui.ts";

// Each test starts on Home after sign-in and reaches Timeline through the
// sidebar (ux.md, "Reachability").

async function signIn(page: Page, user: HubTestUser): Promise<void> {
  await routeTestKeys(page, user, /\/api\/hub\/posts\/create$/);
  await page.goto(`${HUB_PORTAL}/login`);
  await chooseRegion(page, user.tenant);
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

async function createPost(s: Session, body: string): Promise<Post> {
  return expectPost(await s.posts.create({ body }, s), 201);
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
  await expect(
    page.getByRole("heading", { name: "Timeline", level: 1 }),
  ).toBeVisible();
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
  await expect(page.getByLabel("Write a post")).toBeVisible();
  await expect(page.getByRole("link", { name: "0 following" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
});

test("a user below Silver sees the upgrade prompt in place of the composer, and the empty state does not point to it (PST-UI-004, PST-UI-016)", async ({
  page,
  hubUser,
}) => {
  await signIn(page, await hubUser("sgp"));
  await openTimeline(page);

  await expect(page.getByText("Posting needs the Silver plan")).toBeVisible();
  await expect(page.getByLabel("Write a post")).toHaveCount(0);
  await expect(page.getByText(emptyTitle)).toBeVisible();
  await expect(page.getByText(emptyComposer)).toHaveCount(0);
});

test("a followed user's new post shows in the feed after the workers run, and its time link opens the post (PST-TL-001)", async ({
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
  await expect(page.getByRole("link", { name: "1 following" })).toBeVisible();
  await expect(page.getByText(emptyTitle)).toHaveCount(0);
  const cards = page.locator(".ant-card");
  // Newest first: the new post, then the backfilled one.
  await expect(cards.first()).toContainText(words);
  await expect(cards.nth(1)).toContainText(before.body);

  await cards
    .first()
    .getByRole("link", { name: /now|second|minute|ago/ })
    .click();
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/u/${author.user.handle}/posts/${after.post_id}`,
  );
  await expect(page.getByText(words)).toBeVisible();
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
  await page.getByLabel("Write a post").fill(words);
  await page.getByRole("button", { name: "Post", exact: true }).click();
  await expect(cards.first()).toContainText(words);
  await expect(cards.nth(1)).toContainText(theirs);
  await expect(page.getByLabel("Write a post")).toHaveValue("");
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
    await expect(
      page.getByRole("heading", { name: "Timeline", level: 1 }),
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "1 following" })).toBeVisible();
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
