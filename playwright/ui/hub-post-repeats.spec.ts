import { randomUUID } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import type { Post } from "typespec/hub/posts/posts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import { followSettled, HubFollowsAPI } from "../lib/hub-follows.ts";
import {
  expectPost,
  expectTimeline,
  HubPostsAPI,
  HubRepeatsAPI,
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

async function signIn(page: Page, user: HubTestUser): Promise<void> {
  await routeTestKeys(page, user, /\/api\/hub\/posts\/(create|repeat)$/);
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
  repeats: HubRepeatsAPI;
  follows: HubFollowsAPI;
  blocks: HubBlocksAPI;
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
    repeats: new HubRepeatsAPI(hub),
    follows: new HubFollowsAPI(hub),
    blocks: new HubBlocksAPI(hub),
  };
}

/** Only `sgp` offers Silver, which posting needs (PST-POS-001). */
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

function postURL(post: Post): string {
  return `${HUB_PORTAL}/u/${post.owner.handle}/posts/${post.post_id}`;
}

/** The owner's tenant counts a Repeat only after its event arrives. */
async function awaitRepeatCount(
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
        ).repeat_count,
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(count);
}

/** Waits until the reader's Timeline lists the post under a Repeat. */
async function awaitRepeatOnTimeline(
  reader: Session,
  post: Post,
): Promise<void> {
  await expect
    .poll(
      async () =>
        (
          await expectTimeline(
            await reader.posts.timeline({ limit: 50 }, reader.token),
          )
        ).posts.some(
          (candidate) =>
            candidate.post_id === post.post_id && candidate.repeated_by,
        ),
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(true);
}

const reshare = (scope: Page | Locator) =>
  scope.getByRole("button", { name: "Repeat or quote" });

test.describe.configure({ timeout: 90_000 });

test("the re-share icon opens a menu with Repeat and Quote, Repeat then offers Undo repeat, and a free-tier user can repeat (PST-UI-019)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  // A free-tier user in usa1 cannot post but can repeat.
  const viewer = await hubUser("usa1");
  await signIn(page, viewer);
  await page.goto(postURL(post));
  await expect(page.getByText(post.body)).toBeVisible();

  await reshare(page).click();
  await expect(page.getByRole("menuitem", { name: "Quote" })).toBeEnabled();
  await page.getByRole("menuitem", { name: "Repeat", exact: true }).click();
  await expect(page.getByText("Repeated", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("button", {
      name: "Repeat or quote (you repeated this)",
    }),
  ).toBeVisible();

  await reshare(page).click();
  await expect(
    page.getByRole("menuitem", { name: "Repeat", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("menuitem", { name: "Undo repeat" }).click();
  await expect(page.getByText("Repeat undone")).toBeVisible();
  await reshare(page).click();
  await expect(
    page.getByRole("menuitem", { name: "Repeat", exact: true }),
  ).toBeVisible();
});

test("the re-share number follows Repeat and Undo repeat before the server's count does (PST-UI-021)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Counted ${randomUUID()}`);
  // The count stays old, as it does until the owner's tenant hears of it.
  await page.route("**/api/hub/posts/get", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), repeat_count: 0 },
    });
  });
  await signIn(page, await hubUser("sgp"));
  await page.goto(postURL(post));
  const count = page.getByLabel("1 repeat or quote", { exact: true });

  await reshare(page).click();
  await page.getByRole("menuitem", { name: "Repeat", exact: true }).click();
  await expect(count).toHaveText("1");

  await reshare(page).click();
  await page.getByRole("menuitem", { name: "Undo repeat" }).click();
  await expect(page.getByText("Repeat undone")).toBeVisible();
  await expect(count).toHaveCount(0);
});

test("Quote is disabled with its reason on your own post, and Repeat stays enabled (PST-UI-019, PST-RPT-002)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Own ${randomUUID()}`);
  await signIn(page, owner.user);
  await page.goto(postURL(post));
  await expect(page.getByText(post.body)).toBeVisible();

  await reshare(page).click();
  const quote = page.getByRole("menuitem", { name: "Quote" });
  await expect(quote).toHaveAttribute("aria-disabled", "true");
  await expect(quote).toHaveAttribute(
    "title",
    "You cannot quote your own post",
  );
  await expect(
    page.getByRole("menuitem", { name: "Repeat", exact: true }),
  ).toBeEnabled();
});

test("the icon is disabled for a viewer the owner blocked (PST-UI-019)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  const viewer = await session(request, await hubUser("sgp"));
  await signIn(page, viewer.user);
  await page.goto(postURL(post));
  await expect(reshare(page)).toBeEnabled();

  const blocked = await owner.blocks.block(
    { user: viewer.user.handle },
    owner.token,
  );
  expect(blocked.status(), await blocked.text()).toBe(204);
  // The block reaches the viewer's tenant by event, so the page may need a
  // moment to learn of it.
  await expect(async () => {
    await page.reload();
    await expect(reshare(page)).toBeDisabled({ timeout: 2_000 });
  }).toPass({ timeout: 30_000 });
});

test("a follower's Timeline shows the repeater's name, its link opens the repeater's profile, and the re-share count shows as plain text (PST-UI-020, PST-UI-021, PST-RPT-010)", async ({
  page,
  request,
  hubUser,
}) => {
  const author = await session(request, await hubUser("sgp"));
  await upgrade(author);
  const post = await createPost(author, `Original ${randomUUID()}`);
  const repeater = await session(request, await hubUser("sgp"));
  const reader = await session(request, await hubUser("usa1"));
  await follow(reader, repeater);
  const repeated = await repeater.repeats.repeat(
    { owner: author.user.handle, post_id: post.post_id },
    repeater,
  );
  expect(repeated.status(), await repeated.text()).toBe(201);
  await awaitRepeatOnTimeline(reader, post);
  await awaitRepeatCount(reader, post, 1);

  await signIn(page, reader.user);
  await page.getByRole("menuitem", { name: /Timeline$/ }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/timeline`);
  const card = page.locator(".ant-card").filter({ hasText: post.body });
  await expect(
    card.getByLabel("1 repeat or quote", { exact: true }),
  ).toHaveText("1");
  // A repeat entry's icon opens the original (PST-UI-031).
  const icon = card.getByRole("link", { name: "Open the post in a new tab" });
  await expect(icon).toHaveAttribute(
    "href",
    `/u/${author.user.handle}/posts/${post.post_id}`,
  );
  const popup = page.context().waitForEvent("page");
  await icon.click();
  await expect(await popup).toHaveURL(
    `${HUB_PORTAL}/u/${author.user.handle}/posts/${post.post_id}`,
  );
  await card
    .getByRole("link", { name: `${repeater.user.displayName} repeated` })
    .click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/u/${repeater.user.handle}`);
});

test("the repeater's own Posts tab shows You repeated (PST-UI-020, PST-RPT-014)", async ({
  page,
  request,
  hubUser,
}) => {
  const author = await session(request, await hubUser("sgp"));
  await upgrade(author);
  const post = await createPost(author, `Original ${randomUUID()}`);
  const repeater = await session(request, await hubUser("sgp"));
  const repeated = await repeater.repeats.repeat(
    { owner: author.user.handle, post_id: post.post_id },
    repeater,
  );
  expect(repeated.status(), await repeated.text()).toBe(201);

  await signIn(page, repeater.user);
  await page.goto(`${HUB_PORTAL}/u/${repeater.user.handle}`);
  await page.getByRole("tab", { name: "Posts" }).click();
  await expect(page.getByText("You repeated")).toBeVisible();
  await expect(page.getByText(post.body)).toBeVisible();
});

test("a repeat count of 0 shows nothing (PST-UI-021)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  await signIn(page, owner.user);
  await page.goto(postURL(post));
  await expect(page.getByText(post.body)).toBeVisible();
  await expect(page.getByText(/\d+ repeats?$/)).toHaveCount(0);
});

test("a repeater whom the owner blocked can still undo the Repeat, and the menu offers only Undo repeat (PST-UI-019)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  const viewer = await session(request, await hubUser("sgp"));
  const repeated = await viewer.repeats.repeat(
    { owner: owner.user.handle, post_id: post.post_id },
    viewer,
  );
  expect(repeated.status(), await repeated.text()).toBe(201);
  const blocked = await owner.blocks.block(
    { user: viewer.user.handle },
    owner.token,
  );
  expect(blocked.status(), await blocked.text()).toBe(204);

  await signIn(page, viewer.user);
  // The block reaches the viewer's tenant by event, so the page may need a
  // moment to learn of it. The menu then drops Quote.
  await expect(async () => {
    await page.goto(postURL(post));
    await expect(page.getByText(post.body)).toBeVisible({ timeout: 2_000 });
    await reshare(page).click({ timeout: 2_000 });
    await expect(page.getByRole("menuitem", { name: "Quote" })).toHaveCount(0, {
      timeout: 2_000,
    });
  }).toPass({ timeout: 30_000 });
  await expect(
    page.getByRole("menuitem", { name: "Repeat", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("menuitem", { name: "Undo repeat" }).click();
  await expect(page.getByText("Repeat undone")).toBeVisible();
  // With no live Repeat, the block disables the icon again.
  await expect(reshare(page)).toBeDisabled();
});

test("the repeater sees a Repeat of a muted owner on their own Posts tab and can undo it there (PST-RPT-014, PST-UI-019)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  const repeater = await session(request, await hubUser("sgp"));
  const repeated = await repeater.repeats.repeat(
    { owner: owner.user.handle, post_id: post.post_id },
    repeater,
  );
  expect(repeated.status(), await repeated.text()).toBe(201);
  const muted = await repeater.blocks.mute(
    { user: owner.user.handle },
    repeater.token,
  );
  expect(muted.status(), await muted.text()).toBe(204);

  await signIn(page, repeater.user);
  await page.goto(`${HUB_PORTAL}/u/${repeater.user.handle}`);
  await page.getByRole("tab", { name: "Posts" }).click();
  await expect(page.getByText("You repeated")).toBeVisible();
  const card = page.locator(".ant-card").filter({ hasText: post.body });
  await reshare(card).click();
  await page.getByRole("menuitem", { name: "Undo repeat" }).click();
  await expect(page.getByText("Repeat undone")).toBeVisible();

  await page.reload();
  await page.getByRole("tab", { name: "Posts" }).click();
  await expect(page.getByText("No posts yet.")).toBeVisible();
});

test("a Posts tab page of dropped Repeats shows no empty text while Load more is offered (PST-RPT-014)", async ({
  page,
  request,
  hubUser,
}) => {
  test.setTimeout(180_000);
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const repeater = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  // One more than a page of 20, so the first page holds only Repeats of the
  // owner the viewer muted and still carries a next key.
  for (let index = 0; index < 21; index++) {
    const post = await createPost(owner, `Original ${index} ${randomUUID()}`);
    const repeated = await repeater.repeats.repeat(
      { owner: owner.user.handle, post_id: post.post_id },
      repeater,
    );
    expect(repeated.status(), await repeated.text()).toBe(201);
  }
  const muted = await viewer.blocks.mute(
    { user: owner.user.handle },
    viewer.token,
  );
  expect(muted.status(), await muted.text()).toBe(204);

  await signIn(page, viewer.user);
  await page.goto(`${HUB_PORTAL}/u/${repeater.user.handle}`);
  await page.getByRole("tab", { name: "Posts" }).click();
  await expect(page.getByRole("button", { name: "Load more" })).toBeVisible();
  await expect(page.getByText("No posts yet.")).toHaveCount(0);
  await page.getByRole("button", { name: "Load more" }).click();
  await expect(page.getByText("No posts yet.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
});
