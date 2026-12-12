import { randomUUID } from "node:crypto";
import type { APIRequestContext, Page } from "@playwright/test";
import type { OpeningContent } from "typespec/common/openings";
import type { Post } from "typespec/hub/posts/posts";
import type { OrgOpening } from "typespec/orgs/openings/types";
import { hubUserDIDForHandle, insertHubPosts } from "../lib/admin-db.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import { newTabLink } from "../lib/hub-post-link.ts";
import {
  expectNoContent,
  expectPost,
  expectQuotes,
  HubPostsAPI,
  HubQuotesAPI,
  routeTestKeys,
} from "../lib/hub-posts.ts";
import { login } from "../lib/hub-signup.ts";
import { loginOrg, OrgsAPI } from "../lib/orgs-api.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import {
  chooseRegion,
  expect,
  type HubTestUser,
  test,
} from "../lib/region-ui.ts";

/** Signs the user in through the portal's own form. The page's post and
 * quote keys become test keys, so cleanup removes them. */
async function signIn(page: Page, user: HubTestUser): Promise<void> {
  await routeTestKeys(page, user, /\/api\/hub\/posts\/create(-quote)?$/);
  await page.goto(`${HUB_PORTAL}/login`);
  await chooseRegion(page, user.tenant);
  await page.getByLabel("Email address").fill(user.email);
  await page.getByLabel("Password", { exact: true }).fill(user.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
}

interface Session {
  user: HubTestUser;
  token: string;
  /** The user's keys, which cleanup removes. */
  keys: string[];
  hub: HubAPI;
  posts: HubPostsAPI;
  quotes: HubQuotesAPI;
  blocks: HubBlocksAPI;
}

/** An API session for the user, to set up and check state outside the page. */
async function session(
  request: APIRequestContext,
  user: HubTestUser,
): Promise<Session> {
  const hub = new HubAPI(request, user.tenant);
  const token = await login(request, user.tenant, user.email, user.password);
  return {
    user,
    token,
    keys: user.keys,
    hub,
    posts: new HubPostsAPI(hub),
    quotes: new HubQuotesAPI(hub),
    blocks: new HubBlocksAPI(hub),
  };
}

/** Moves the user to Silver, which posting needs (PST-POS-001). */
async function upgrade(s: Session): Promise<void> {
  const key = hubIdempotencyKey();
  s.user.keys.push(key);
  const response = await s.hub.setSubscriptionPlan(
    { plan_oid: "hub-silver-tier", billing_interval: "month" },
    { token: s.token, idempotencyKey: key },
  );
  expect(response.status(), await response.text()).toBe(200);
}

async function createPost(s: Session, body: string): Promise<Post> {
  return expectPost(await s.posts.create({ body }, s), 201);
}

/** Quotes `target` as `s` through the API. */
async function quoteOf(s: Session, target: Post, body: string): Promise<Post> {
  return expectPost(
    await s.quotes.create(
      {
        target: {
          type: "timeline_post",
          owner: target.owner.handle,
          post_id: target.post_id,
        },
        body,
      },
      s,
    ),
    201,
  );
}

function postURL(post: Post): string {
  return `${HUB_PORTAL}/u/${post.owner.handle}/posts/${post.post_id}`;
}

/** The owner's tenant records a quote only after `hub-post-quoted` arrives. */
async function awaitQuoteCount(
  s: Session,
  target: Post,
  count: number,
): Promise<void> {
  await expect
    .poll(
      async () =>
        (
          await expectPost(
            await s.posts.get(
              { owner: target.owner.handle, post_id: target.post_id },
              s.token,
            ),
            200,
          )
        ).quote_count,
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(count);
}

async function openQuoteDialog(page: Page, name: string) {
  await page.getByRole("button", { name: "Repeat or quote" }).click();
  await page.getByRole("menuitem", { name: "Quote" }).click();
  const dialog = page.getByRole("dialog", { name });
  await expect(dialog).toBeVisible();
  return dialog;
}

test.describe.configure({ timeout: 90_000 });

test("a free-tier user quotes a post from its card and sees the embed", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  const quoter = await hubUser("sgp");
  await signIn(page, quoter);
  await page.goto(`${HUB_PORTAL}/u/${owner.user.handle}`);
  await page.getByRole("tab", { name: "Posts" }).click();

  const dialog = await openQuoteDialog(page, "Quote this post");
  await expect(dialog.getByText(post.body)).toBeVisible();
  // The preview has no new-tab icon (PST-UI-031).
  await expect(newTabLink(dialog)).toHaveCount(0);
  const submit = dialog.getByRole("button", { name: "Post quote" });
  await expect(submit).toBeDisabled();
  const words = `My view ${randomUUID()}`;
  await dialog.getByLabel("Add your words").fill(words);
  await expect(submit).toBeEnabled();
  await submit.click();

  await expect(page.getByText("Your quote was posted.")).toBeVisible();
  await expect(page).toHaveURL(
    new RegExp(`/u/${quoter.handle}/posts/[0-9a-z]{40}$`),
  );
  await expect(page.getByText(words)).toBeVisible();
  const embed = page.getByRole("group", { name: "Quoted item" });
  await expect(embed).toContainText(post.body);
  await expect(embed).not.toContainText(`@${owner.user.handle}`);
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("a user quotes an Opening from its page and sees the Opening in the embed", async ({
  page,
  request,
  hubUser,
  org,
}) => {
  const remote = await org("usa1");
  const api = new OrgsAPI(request, "usa1");
  const orgToken = await loginOrg(api, remote);
  const title = `Quotable ${randomUUID().slice(0, 8)}`;
  const content: OpeningContent = {
    title,
    description: "Build reliable services",
    language: "en",
    employing_country: "SG",
    work_arrangement: "hybrid",
    employment_type: "full_time",
    positions: 1,
  };
  const created = await api.createOpening(orgToken, {
    content,
    hiring_manager_email: remote.emailAddress,
    recruiter_email: remote.emailAddress,
    team_member_emails: [],
  });
  expect(created.status(), await created.text()).toBe(201);
  const draft = (await created.json()) as OrgOpening;
  const published = await api.requestOpeningChange(orgToken, {
    opening_number: draft.opening_number,
    version: draft.version,
    kind: "publish",
  });
  expect(published.status(), await published.text()).toBe(200);

  const quoter = await hubUser("sgp");
  await signIn(page, quoter);
  await page.goto(
    `${HUB_PORTAL}/org/${remote.domain}/openings/${draft.opening_number}`,
  );
  await page.getByRole("button", { name: "Quote", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Quote this Opening" });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByText(title)).toBeVisible();
  const words = `Worth a look ${randomUUID()}`;
  await dialog.getByLabel("Add your words").fill(words);
  await dialog.getByRole("button", { name: "Post quote" }).click();

  await expect(page.getByText("Your quote was posted.")).toBeVisible();
  await expect(page).toHaveURL(
    new RegExp(`/u/${quoter.handle}/posts/[0-9a-z]{40}$`),
  );
  await expect(page.getByText(words)).toBeVisible();
  await expect(page.getByRole("link", { name: title })).toBeVisible();
});

test("cancel closes the dialog, posts nothing, and keeps no draft", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  const quoter = await session(request, await hubUser("sgp"));
  await signIn(page, quoter.user);
  await page.goto(postURL(post));

  let dialog = await openQuoteDialog(page, "Quote this post");
  await dialog.getByLabel("Add your words").fill("A draft");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  dialog = await openQuoteDialog(page, "Quote this post");
  await expect(dialog.getByLabel("Add your words")).toHaveValue("");
  const listed = await expectQuotes(
    await quoter.quotes.list(
      { owner: owner.user.handle, post_id: post.post_id },
      quoter.token,
    ),
  );
  expect(listed.posts).toHaveLength(0);
});

test("a block after the page loaded shows the refusal in the dialog", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  const quoter = await hubUser("sgp");
  await signIn(page, quoter);
  await page.goto(postURL(post));
  await expect(
    page.getByRole("button", { name: "Repeat or quote" }),
  ).toBeVisible();

  const blocked = await owner.blocks.block(
    { user: quoter.handle },
    owner.token,
  );
  expect(blocked.status(), await blocked.text()).toBe(204);

  const dialog = await openQuoteDialog(page, "Quote this post");
  await dialog.getByLabel("Add your words").fill("Too late");
  await dialog.getByRole("button", { name: "Post quote" }).click();
  await expect(dialog.getByText("You cannot quote this post.")).toBeVisible();
  await expect(dialog).toBeVisible();
});

test("the daily limit shows its message in the dialog", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  const quoter = await hubUser("sgp");
  insertHubPosts(hubUserDIDForHandle(quoter.handle, quoter.tenant), "sgp", 100);
  await signIn(page, quoter);
  await page.goto(postURL(post));

  const dialog = await openQuoteDialog(page, "Quote this post");
  await dialog.getByLabel("Add your words").fill("One too many");
  await dialog.getByRole("button", { name: "Post quote" }).click();
  await expect(
    dialog.getByText("You reached your limit of posts for today."),
  ).toBeVisible();
});

test("the owner's own post has a disabled Quote button, another user's post has one (PST-UI-010)", async ({
  page,
  browser,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Own ${randomUUID()}`);
  const viewer = await hubUser("sgp");

  await signIn(page, owner.user);
  await page.goto(postURL(post));
  await expect(page.getByText(post.body)).toBeVisible();
  await page.getByRole("button", { name: "Repeat or quote" }).click();
  await expect(page.getByRole("menuitem", { name: "Quote" })).toHaveAttribute(
    "aria-disabled",
    "true",
  );

  const other = await (await browser.newContext()).newPage();
  await signIn(other, viewer);
  await other.goto(postURL(post));
  await expect(
    other.getByRole("button", { name: "Repeat or quote" }),
  ).toBeEnabled();
  await other.getByRole("button", { name: "Repeat or quote" }).click();
  await expect(other.getByRole("menuitem", { name: "Quote" })).toBeEnabled();
});

test("a quote count of 0 is not shown a higher count is plain text, and the Quotes tab lists the quotes with no Detach (PST-UI-010)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Counted ${randomUUID()}`);
  const quoter = await session(request, await hubUser("sgp"));
  await signIn(page, owner.user);
  await page.goto(postURL(post));
  await expect(page.getByLabel("0 repeats and quotes")).toHaveCount(0);

  const quote = await quoteOf(quoter, post, `Quote ${randomUUID()}`);
  await awaitQuoteCount(owner, post, 1);
  await page.reload();
  await expect(page.getByLabel("1 repeat or quote")).toHaveText("1");
  await expect(
    page.getByRole("link", { name: "1 repeat or quote" }),
  ).toHaveCount(0);
  await page.getByRole("tab", { name: "Quotes" }).click();
  await expect(page).toHaveURL(`${postURL(post)}?tab=quotes`);
  await expect(page.getByText(quote.body)).toBeVisible();
  await expect(page.getByRole("button", { name: "Detach" })).toHaveCount(0);
});

test("a quote of a quote embeds one level and shows its target as a link", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const quoter = await session(request, await hubUser("sgp"));
  const post = await createPost(owner, `Root ${randomUUID()}`);
  const inner = await quoteOf(quoter, post, `Inner ${randomUUID()}`);
  const outer = await quoteOf(owner, inner, `Outer ${randomUUID()}`);
  await signIn(page, owner.user);
  await page.goto(postURL(outer));

  const embed = page.getByRole("group", { name: "Quoted item" });
  await expect(embed).toContainText(inner.body);
  await expect(embed).not.toContainText(post.body);
  await expect(embed).toContainText(
    `Quotes a post by ${owner.user.displayName}`,
  );
  await expect(embed.getByRole("link", { name: "Open it" })).toHaveAttribute(
    "href",
    `/u/${owner.user.handle}/posts/${post.post_id}`,
  );
  // The embed has no "Open original post" link; its icon opens the original
  // (PST-UI-031).
  await expect(
    embed.getByRole("link", { name: "Open original post" }),
  ).toHaveCount(0);
  await expect(newTabLink(embed)).toHaveAttribute(
    "href",
    `/u/${quoter.user.handle}/posts/${inner.post_id}`,
  );
});

test("a click on a quoted post opens the original (PST-UI-023)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const quoter = await session(request, await hubUser("sgp"));
  const post = await createPost(owner, `Source ${randomUUID()}`);
  const quote = await quoteOf(quoter, post, `Comment ${randomUUID()}`);
  await signIn(page, quoter.user);
  await page.goto(postURL(quote));

  await page
    .getByRole("group", { name: "Quoted item" })
    .getByText(post.body)
    .click();
  await expect(page).toHaveURL(postURL(post));

  // The icon opens the original in a new tab and leaves this tab alone.
  await page.goBack();
  const embed = page.getByRole("group", { name: "Quoted item" });
  const icon = newTabLink(embed);
  await expect(icon).toHaveAttribute("target", "_blank");
  await expect(icon).toHaveAttribute("rel", /noopener/);
  await expect(icon).toHaveAttribute(
    "href",
    `/u/${owner.user.handle}/posts/${post.post_id}`,
  );
  const popup = page.context().waitForEvent("page");
  await icon.click();
  await expect(await popup).toHaveURL(postURL(post));
  await expect(page).toHaveURL(postURL(quote));
  // The time is plain text, not a link.
  await expect(
    embed.getByRole("link", { name: /ago|now|minute|second/ }),
  ).toHaveCount(0);
});

test("an embed whose target was removed shows the unavailable text", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const quoter = await session(request, await hubUser("sgp"));
  const post = await createPost(owner, `Doomed ${randomUUID()}`);
  const quote = await quoteOf(quoter, post, `About it ${randomUUID()}`);
  await signIn(page, quoter.user);
  await page.goto(postURL(quote));
  await expect(page.getByRole("group", { name: "Quoted item" })).toContainText(
    post.body,
  );

  await expectNoContent(
    await owner.posts.remove({ post_id: post.post_id }, owner.token),
  );
  await page.reload();
  const embed = page.getByRole("group", { name: "Quoted item" });
  await expect(embed).toContainText("This post is not available");
  await expect(embed).toContainText(
    "It was removed, or its region did not answer. Try again later.",
  );
  await expect(newTabLink(embed)).toHaveCount(0);
  await expect(embed).not.toContainText(post.body);
});

test("the Quotes tab pages with Load more", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const quoter = await session(request, await hubUser("sgp"));
  const post = await createPost(owner, `Popular ${randomUUID()}`);
  for (let i = 1; i <= 21; i++) await quoteOf(quoter, post, `Quote ${i}`);
  await awaitQuoteCount(owner, post, 21);
  await signIn(page, owner.user);
  await page.goto(`${postURL(post)}?tab=quotes`);

  await expect(
    page.getByRole("tab", { name: "Quotes", selected: true }),
  ).toBeVisible();
  const quotes = page.getByText(/^Quote \d+$/);
  await expect(quotes).toHaveCount(20);
  await page.getByRole("button", { name: "Load more" }).click();
  await expect(quotes).toHaveCount(21);
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
});

test("a partial page shows the notice", async ({ page, request, hubUser }) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const post = await createPost(owner, `Original ${randomUUID()}`);
  await signIn(page, owner.user);
  await page.route("**/api/hub/posts/list-quotes", (route) =>
    route.fulfill({ json: { posts: [], partial: true } }),
  );
  await page.goto(`${postURL(post)}?tab=quotes`);

  await expect(
    page.getByText("Some items are not available now. Try again later."),
  ).toBeVisible();
});
