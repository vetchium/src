import { randomUUID } from "node:crypto";
import type { APIRequestContext, Page } from "@playwright/test";
import type { OperationStatus } from "typespec/hub/operations/operations";
import type { Post } from "typespec/hub/posts/posts";
import {
  databaseNow,
  hubSubscriptionAuditEvents,
  hubUserDIDForHandle,
  insertHubPosts,
  moveHubPostCreatedAtBack,
  setHubSubscriptionPeriod,
} from "../lib/admin-db.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import { newTabLink, openPostFromCard } from "../lib/hub-post-link.ts";
import { chooseMenuItem, expectMenuItem } from "../lib/hub-post-menu.ts";
import { expectPost, HubPostsAPI, routeTestKeys } from "../lib/hub-posts.ts";
import { login } from "../lib/hub-signup.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import {
  chooseRegion,
  expect,
  type HubTestUser,
  searchAndChooseOption,
  test,
} from "../lib/region-ui.ts";

/** Signs the user in through the portal's own form. The page's post keys
 * become test keys, so cleanup removes them. */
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
  hub: HubAPI;
  token: string;
  /** The user's keys, which cleanup removes. */
  keys: string[];
  posts: HubPostsAPI;
}

/** An API session for the user, to set up and check state outside the page. */
async function session(
  request: APIRequestContext,
  user: HubTestUser,
): Promise<Session> {
  const hub = new HubAPI(request, user.tenant);
  const token = await login(request, user.tenant, user.email, user.password);
  return { hub, token, keys: user.keys, posts: new HubPostsAPI(hub) };
}

/** Moves the user to Silver, which posting needs (PST-POS-001). */
async function upgrade(user: HubTestUser, s: Session): Promise<void> {
  const key = hubIdempotencyKey();
  user.keys.push(key);
  const response = await s.hub.setSubscriptionPlan(
    { plan_oid: "hub-silver-tier", billing_interval: "month" },
    { token: s.token, idempotencyKey: key },
  );
  expect(response.status(), await response.text()).toBe(200);
}

async function createPost(
  s: Session,
  body: string,
  extra: { allow_replies?: boolean } = {},
): Promise<Post> {
  return expectPost(await s.posts.create({ body, ...extra }, s), 201);
}

function postURL(address: string, post: Post): string {
  return `${HUB_PORTAL}/u/${address}/posts/${post.post_id}`;
}

async function openPostsTab(page: Page, handle: string): Promise<void> {
  await page.goto(`${HUB_PORTAL}/u/${handle}`);
  await page.getByRole("tab", { name: "Posts" }).click();
}

test("a Silver owner composes a post and sees it on the Posts tab", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  await signIn(page, me);
  await openPostsTab(page, me.handle);

  await expect(page.getByText("No posts yet.")).toBeVisible();
  const words = `Hello ${randomUUID()}\nsecond line`;
  await page.getByRole("button", { name: "New post" }).click();
  const box = page.getByRole("textbox", { name: "Write a post" });
  await box.fill(words);
  await page.getByRole("button", { name: "Post", exact: true }).click();
  await expect(page.getByText(`Hello ${words.slice(6, 42)}`)).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByText("No posts yet.")).toHaveCount(0);

  const listed = await s.posts.list({ owner: me.handle }, s.token);
  expect(((await listed.json()) as { posts: Post[] }).posts).toHaveLength(1);
});

test("the counter shows 512 of 512 and the 513th character blocks posting", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  await signIn(page, me);
  await openPostsTab(page, me.handle);

  await page.getByRole("button", { name: "New post" }).click();
  const box = page.getByRole("textbox", { name: "Write a post" });
  const submit = page.getByRole("button", { name: "Post", exact: true });
  await expect(submit).toBeDisabled();
  await box.fill("a".repeat(512));
  await expect(page.getByText("512 of 512 characters")).toBeVisible();
  await expect(submit).toBeEnabled();
  await box.fill("a".repeat(513));
  await expect(page.getByText("513 of 512 characters")).toBeVisible();
  await expect(submit).toBeDisabled();

  const listed = await s.posts.list({ owner: me.handle }, s.token);
  expect(((await listed.json()) as { posts: Post[] }).posts).toHaveLength(0);
});

test("the composer shows the limit message after 100 posts in 24 hours", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  insertHubPosts(hubUserDIDForHandle(me.handle, me.tenant), me.tenant, 100);
  await signIn(page, me);
  await openPostsTab(page, me.handle);

  await page.getByRole("button", { name: "New post" }).click();
  await page
    .getByRole("textbox", { name: "Write a post" })
    .fill("One too many");
  await page.getByRole("button", { name: "Post", exact: true }).click();
  await expect(
    page.getByText("You reached your limit of posts for today."),
  ).toBeVisible();
  await expect(page.getByText("One too many")).toHaveCount(1);
});

test("a free-tier owner sees the upgrade prompt and no composer", async ({
  page,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  await signIn(page, me);
  await openPostsTab(page, me.handle);

  await expect(page.getByText("Posting needs the Silver plan")).toBeVisible();
  await expect(page.getByRole("link", { name: "View plans" })).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Write a post" })).toHaveCount(
    0,
  );
});

test("another user sees the posts but no composer and no owner controls", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await hubUser("sgp");
  const viewer = await hubUser("sgp");
  const s = await session(request, owner);
  await upgrade(owner, s);
  const post = await createPost(s, `Visible ${randomUUID()}`);
  await signIn(page, viewer);
  await openPostsTab(page, owner.handle);

  await expect(page.getByText(post.body ?? "")).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Write a post" })).toHaveCount(
    0,
  );
  await expect(page.getByText("Posting needs the Silver plan")).toHaveCount(0);

  await page.goto(postURL(owner.handle, post));
  await expect(page.getByText(post.body ?? "")).toBeVisible();
  await expectMenuItem(page, "Post actions", "Edit", false);
  await expectMenuItem(page, "Post actions", "Remove", false);
  await expect(page.getByText("Replies, quotes, and lock")).toHaveCount(0);
});

test("the owner edits inside the window and the post shows the edited label", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  const post = await createPost(s, `Before ${randomUUID()}`);
  await signIn(page, me);
  await page.goto(postURL(me.handle, post));

  await expect(page.getByText("edited", { exact: true })).toHaveCount(0);
  await chooseMenuItem(page, "Post actions", "Edit");
  const after = `After ${randomUUID()}`;
  await page.getByLabel("Edit your post").fill(after);
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(page.getByText(after)).toBeVisible();
  await expect(page.getByText("edited", { exact: true })).toBeVisible();
  await expect(page.getByLabel("Edit your post")).toHaveCount(0);

  const read = await expectPost(
    await s.posts.get({ owner: me.handle, post_id: post.post_id }, s.token),
    200,
  );
  expect(read).toMatchObject({ body: after, edited: true, revision: 2 });
});

test("cancelling an edit keeps the words", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  const post = await createPost(s, `Keep ${randomUUID()}`);
  await signIn(page, me);
  await page.goto(postURL(me.handle, post));

  await chooseMenuItem(page, "Post actions", "Edit");
  await page.getByLabel("Edit your post").fill("Changed my mind");
  await page.getByRole("button", { name: "Cancel" }).click();
  await expect(page.getByLabel("Edit your post")).toHaveCount(0);
  await expect(page.getByText(post.body ?? "")).toBeVisible();
  await expect(page.getByText("edited", { exact: true })).toHaveCount(0);
});

test("a post older than 30 minutes has no Edit button but keeps Remove", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  const post = await createPost(s, `Old ${randomUUID()}`);
  await signIn(page, me);
  await page.goto(postURL(me.handle, post));
  await expectMenuItem(page, "Post actions", "Edit", true);

  moveHubPostCreatedAtBack(post.post_id, me.tenant, 31);
  await page.reload();
  await expect(page.getByText(post.body ?? "")).toBeVisible();
  await expectMenuItem(page, "Post actions", "Remove", true);
  await expectMenuItem(page, "Post actions", "Edit", false);
});

test("remove asks for a confirmation, cancel keeps the post, confirm removes it", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  const post = await createPost(s, `Doomed ${randomUUID()}`);
  await signIn(page, me);
  await page.goto(postURL(me.handle, post));

  await chooseMenuItem(page, "Post actions", "Remove");
  const dialog = page.getByRole("dialog", { name: "Remove this post?" });
  await expect(dialog).toContainText("You cannot undo this.");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  const kept = await s.posts.get(
    { owner: me.handle, post_id: post.post_id },
    s.token,
  );
  expect(kept.status()).toBe(200);

  await chooseMenuItem(page, "Post actions", "Remove");
  await page
    .getByRole("dialog", { name: "Remove this post?" })
    .getByRole("button", { name: "Remove" })
    .click();
  await expect(page.getByText("Your post was removed.")).toBeVisible();
  await expect(page).toHaveURL(`${HUB_PORTAL}/u/${me.handle}`);
  const gone = await s.posts.get(
    { owner: me.handle, post_id: post.post_id },
    s.token,
  );
  expect(gone.status()).toBe(404);

  await page.goto(postURL(me.handle, post));
  await expect(page.getByText("Post not found")).toBeVisible();
});

/** Picks catalog tags in the composer's or the dialog's "Tags" select. */
async function pickTags(page: Page, names: string[]): Promise<void> {
  const select = page.getByRole("combobox", { name: "Tags" });
  for (const name of names) {
    await searchAndChooseOption(page, select, name);
  }
}

/** The open tag list covers the controls below it: close it and wait until
 * it is gone, so a click on them never lands on an option. */
async function closeTagList(page: Page): Promise<void> {
  await page.getByRole("combobox", { name: "Tags" }).press("Escape");
  await expect(
    page.locator(".ant-select-dropdown:not(.ant-select-dropdown-hidden)"),
  ).toHaveCount(0);
}

test("a Silver owner composes a post with two tags and replies off from Timeline, and the post page shows them (PST-UI-006, PST-TAG-005)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  await signIn(page, me);
  await page.getByRole("menuitem", { name: /Timeline$/ }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/timeline`);

  const words = `Tagged ${randomUUID()}`;
  await page.getByRole("button", { name: "New post" }).click();
  await page.getByRole("textbox", { name: "Write a post" }).fill(words);
  await pickTags(page, ["Go", "Rust"]);
  await closeTagList(page);
  // The composer has a switch, no policy selects.
  await expect(page.getByLabel("Who can reply")).toHaveCount(0);
  await expect(page.getByLabel("Who can quote")).toHaveCount(0);
  const allow = page.getByRole("switch", { name: "Allow replies" });
  await expect(allow).toBeChecked();
  await allow.click();
  await page.getByRole("button", { name: "Post", exact: true }).click();
  const card = page.locator(".ant-card").filter({ hasText: words });
  await expect(card).toBeVisible();
  // The dialog closes, and the next one opens with replies on again.
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await page.getByRole("button", { name: "New post" }).click();
  await expect(allow).toBeChecked();
  await page.getByRole("button", { name: "Cancel" }).click();

  const listed = await s.posts.list({ owner: me.handle }, s.token);
  const [post] = ((await listed.json()) as { posts: Post[] }).posts;
  expect(post).toMatchObject({
    tags: ["golang", "rust"],
    allow_replies: false,
  });

  await openPostFromCard(page, newTabLink(card));
  const tags = page.getByRole("list", { name: "Tags of this post" });
  await expect(tags.getByText("Go", { exact: true })).toBeVisible();
  await expect(tags.getByText("Rust", { exact: true })).toBeVisible();
  // A tag is not a link.
  await expect(tags.getByRole("link")).toHaveCount(0);
  await expectMenuItem(page, "Post actions", "Turn on replies", true);
});

test("the tag picker holds at most 3 tags (PST-TAG-001)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  await signIn(page, me);
  await openPostsTab(page, me.handle);

  await page.getByRole("button", { name: "New post" }).click();
  await pickTags(page, ["Go", "Rust", "Python"]);
  // The list stays open with every other tag out of reach.
  await expect(
    page
      .locator(".ant-select-dropdown:visible")
      .getByTitle("Accounting", { exact: true }),
  ).toHaveClass(/ant-select-item-option-disabled/);
});

test("the owner edits the tags with the words inside the window, and the page shows the change (PST-UI-005)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  const post = await expectPost(
    await s.posts.create(
      { body: `Retag ${randomUUID()}`, tags: ["golang"] },
      s,
    ),
    201,
  );
  await signIn(page, me);
  await page.goto(postURL(me.handle, post));
  const tags = page.getByRole("list", { name: "Tags of this post" });
  await expect(tags.getByText("Go", { exact: true })).toBeVisible();

  await chooseMenuItem(page, "Post actions", "Edit");
  // Backspace removes the last tag, Go; then add Rust.
  await page.getByRole("combobox", { name: "Tags" }).press("Backspace");
  await pickTags(page, ["Rust"]);
  await closeTagList(page);
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(tags.getByText("Rust", { exact: true })).toBeVisible();
  await expect(tags.getByText("Go", { exact: true })).toHaveCount(0);

  const read = await expectPost(
    await s.posts.get({ owner: me.handle, post_id: post.post_id }, s.token),
    200,
  );
  expect(read).toMatchObject({ tags: ["rust"], revision: 2 });
});

test("the owner turns replies off and on with a switch that saves at once", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  const post = await createPost(s, `Switch ${randomUUID()}`);
  await signIn(page, me);
  await page.goto(postURL(me.handle, post));

  await expectMenuItem(page, "Post actions", "Turn off replies", true);
  await chooseMenuItem(page, "Post actions", "Turn off replies");
  await expect(page.getByText("Replies are off")).toBeVisible();
  await expectMenuItem(page, "Post actions", "Turn on replies", true);
  // The owner still sees the composer.
  await expect(page.locator("#reply-body-post")).toBeVisible();
  let read = await expectPost(
    await s.posts.get({ owner: me.handle, post_id: post.post_id }, s.token),
    200,
  );
  expect(read).toMatchObject({ allow_replies: false });

  await chooseMenuItem(page, "Post actions", "Turn on replies");
  await expect(page.getByText("Replies are on")).toBeVisible();
  read = await expectPost(
    await s.posts.get({ owner: me.handle, post_id: post.post_id }, s.token),
    200,
  );
  expect(read).toMatchObject({ allow_replies: true });
});

test("the post page has no heading and no Save button, and keeps the owner actions in a menu", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp", { displayName: "Heading Owner" });
  const s = await session(request, me);
  await upgrade(me, s);
  const post = await createPost(s, `Heading ${randomUUID()}`);
  await signIn(page, me);
  await page.goto(postURL(me.handle, post));

  await expect(page.getByRole("heading", { level: 1 })).toHaveCount(0);
  await expectMenuItem(page, "Post actions", "Turn off replies", true);
  await expect(page.getByRole("switch", { name: "Allow replies" })).toHaveCount(
    0,
  );
  await expect(
    page.getByRole("button", { name: "Save", exact: true }),
  ).toHaveCount(0);
  await expect(page.getByText("Unsaved changes")).toHaveCount(0);
});

test("a top-level post of an owner below Silver has no Edit button", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const s = await session(request, me);
  await upgrade(me, s);
  const post = await createPost(s, `Frozen ${randomUUID()}`);
  await signIn(page, me);
  await page.goto(postURL(me.handle, post));
  await expectMenuItem(page, "Post actions", "Edit", true);

  // The downgrade applies when the period ends, so the period moves into the
  // past and the worker applies it (PST-POS-008).
  const key = hubIdempotencyKey();
  me.keys.push(key);
  const response = await s.hub.setSubscriptionPlan(
    { plan_oid: "hub-free-tier" },
    { token: s.token, idempotencyKey: key },
  );
  expect(response.status(), await response.text()).toBe(200);
  const did = hubUserDIDForHandle(me.handle, me.tenant);
  const now = databaseNow(me.tenant);
  const start = new Date(
    Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - 1, 1),
  );
  const end = new Date(
    Date.UTC(start.getUTCFullYear(), start.getUTCMonth() + 1, 1),
  );
  setHubSubscriptionPeriod(did, me.tenant, { anchor: start, start, end });
  await expect
    .poll(
      () =>
        hubSubscriptionAuditEvents(did, me.tenant).filter(
          (event) =>
            event.action === "hub.subscription.scheduled-change-applied",
        ).length,
      { timeout: 30_000, intervals: [500] },
    )
    .toBeGreaterThan(0);

  await page.reload();
  await expectMenuItem(page, "Post actions", "Remove", true);
  await expectMenuItem(page, "Post actions", "Edit", false);
});

test("the Posts tab loads 20 posts and Load more adds the rest", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await hubUser("sgp");
  const viewer = await hubUser("sgp");
  const s = await session(request, owner);
  await upgrade(owner, s);
  insertHubPosts(
    hubUserDIDForHandle(owner.handle, owner.tenant),
    owner.tenant,
    25,
  );
  await signIn(page, viewer);
  await openPostsTab(page, owner.handle);

  const cards = page.getByText(/^Filler \d+$/);
  await expect(cards).toHaveCount(20);
  await page.getByRole("button", { name: "Load more" }).click();
  await expect(cards).toHaveCount(25);
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
});

test("an alias in the post URL redirects to the handle URL", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await hubUser("sgp");
  const viewer = await hubUser("sgp");
  const s = await session(request, owner);
  await upgrade(owner, s);
  const post = await createPost(s, `Aliased ${randomUUID()}`);
  const alias = `alias-${randomUUID().replaceAll("-", "").slice(0, 18)}`;
  const key = hubIdempotencyKey();
  owner.keys.push(key);
  const claim = await s.hub.setAlias(
    { profile_alias: alias },
    { token: s.token, idempotencyKey: key },
  );
  expect(claim.status(), await claim.text()).toBe(202);
  const operationID = ((await claim.json()) as { operation_id: string })
    .operation_id;
  await expect
    .poll(
      async () =>
        (
          (await (
            await s.hub.operationStatus({ operation_id: operationID }, s.token)
          ).json()) as OperationStatus
        ).state,
      { timeout: 15_000 },
    )
    .toBe("succeeded");

  await signIn(page, viewer);
  await page.goto(postURL(alias, post));
  await expect(page).toHaveURL(postURL(owner.handle, post));
  await expect(page.getByText(post.body ?? "")).toBeVisible();
});

test("an unknown post and a malformed post ID show not found", async ({
  page,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  await signIn(page, me);
  await page.goto(
    `${HUB_PORTAL}/u/${me.handle}/posts/${"0".repeat(20)}${"a".repeat(20)}`,
  );
  await expect(page.getByText("Post not found")).toBeVisible();
  await page.goto(`${HUB_PORTAL}/u/${me.handle}/posts/not-an-id`);
  await expect(page.getByText("Post not found")).toBeVisible();
});

test("a muted owner shows the notice and no posts", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await hubUser("sgp");
  const viewer = await hubUser("sgp");
  const s = await session(request, owner);
  await upgrade(owner, s);
  const post = await createPost(s, `Muted ${randomUUID()}`);
  const v = await session(request, viewer);
  const blocks = new HubBlocksAPI(v.hub);
  expect((await blocks.mute({ user: owner.handle }, v.token)).status()).toBe(
    204,
  );
  await signIn(page, viewer);
  await openPostsTab(page, owner.handle);

  await expect(page.getByText("You muted this user")).toBeVisible();
  await expect(page.getByText(post.body ?? "")).toHaveCount(0);
});

test("a viewer in another region reads a remote owner's posts and post page", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await hubUser("sgp", { displayName: "Remote Owner" });
  const viewer = await hubUser("usa1", { residentCountry: "US" });
  const s = await session(request, owner);
  await upgrade(owner, s);
  const post = await createPost(s, `Remote ${randomUUID()}`);
  await signIn(page, viewer);
  await openPostsTab(page, owner.handle);

  await expect(page.getByText(post.body ?? "")).toBeVisible();
  await expect(page.getByText("Remote Owner").first()).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Write a post" })).toHaveCount(
    0,
  );
  await openPostFromCard(page, newTabLink(page).first());
  await expect(page).toHaveURL(postURL(owner.handle, post));
  await expect(page.getByText(post.body ?? "")).toBeVisible();
});

test("the blocks page shows display names from the profile cards", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await hubUser("sgp");
  const other = await hubUser("sgp", { displayName: "Carded Person" });
  const s = await session(request, me);
  const blocks = new HubBlocksAPI(s.hub);
  expect((await blocks.block({ user: other.handle }, s.token)).status()).toBe(
    204,
  );
  await signIn(page, me);
  await page.goto(`${HUB_PORTAL}/settings/blocks`);

  await expect(
    page.getByRole("link", { name: `@${other.handle}` }),
  ).toBeVisible();
  await expect(page.getByText("Carded Person")).toBeVisible();
});
