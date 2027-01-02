import { randomUUID } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import type { OperationStatus } from "typespec/hub/operations/operations";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import {
  expectImage,
  expectStatus,
  HubArticlesAPI,
  type PublishedArticle,
  publishArticle,
} from "../lib/hub-articles.ts";
import { followSettled, HubFollowsAPI } from "../lib/hub-follows.ts";
import { chooseMenuItem, expectMenuItem } from "../lib/hub-post-menu.ts";
import {
  Cast,
  expectNoContent,
  expectTimeline,
  HubPostsAPI,
  HubQuotesAPI,
  HubRepliesAPI,
  type PostUser,
  routeTestKeys,
} from "../lib/hub-posts.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import { makePNG } from "../lib/profile-picture-fixture.ts";

// Each journey starts on Home after sign-in and reaches its screen by clicks
// (ux.md, "Reachability").

test.describe.configure({ timeout: 120_000 });

let cast: Cast;
test.beforeEach(({ request }) => {
  cast = new Cast(request);
});
test.afterEach(() => {
  cast.cleanup();
});

function articlesOf(request: APIRequestContext, user: PostUser) {
  return new HubArticlesAPI(new HubAPI(request, user.tenant));
}

async function signIn(page: Page, user: PostUser): Promise<void> {
  await routeTestKeys(
    page,
    user,
    /\/api\/hub\/posts\/(reply|repeat|create-quote)$/,
  );
  await page.goto(`${HUB_PORTAL}/login`);
  await page.getByLabel("Email address").fill(user.email);
  await page.getByLabel("Password", { exact: true }).fill(user.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
}

/** A sidebar entry. Its accessible name starts with the icon's label. */
function navigation(page: Page, name: string): Locator {
  return page.getByRole("menuitem", { name: new RegExp(`(^| )${name}$`) });
}

async function follow(
  request: APIRequestContext,
  reader: PostUser,
  author: PostUser,
): Promise<void> {
  await followSettled(
    new HubFollowsAPI(new HubAPI(request, reader.tenant)),
    reader.token,
    author.handle,
    cast.key(reader),
  );
}

async function awaitOnTimeline(
  request: APIRequestContext,
  reader: PostUser,
  postID: string,
): Promise<void> {
  const posts = new HubPostsAPI(new HubAPI(request, reader.tenant));
  await expect
    .poll(
      async () =>
        (
          await expectTimeline(
            await posts.timeline({ limit: 50 }, reader.token),
          )
        ).posts.some((post) => post.post_id === postID),
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(true);
}

/** The card of a list that shows this title. */
function card(page: Page, title: string): Locator {
  return page
    .locator(".ant-card")
    .filter({ has: page.getByRole("heading", { name: title }) })
    .first();
}

const longText = (end: string) =>
  `${"A sentence about the work of one queue. ".repeat(60)}\n\n${end}`;

function addressOf(author: PostUser, article: PublishedArticle): string {
  return `${HUB_PORTAL}/u/${author.handle}/articles/${article.slug}`;
}

test("Timeline to the Article, and a reply's time to its reply link (ART-UI-001)", async ({
  page,
  request,
}) => {
  const author = await cast.silver("sgp", "Article Author");
  const reader = await cast.user("sgp", "Article Reader");
  await follow(request, reader, author);
  const api = articlesOf(request, author);
  const title = `Queues ${randomUUID()}`;
  const end = `The last words ${randomUUID()}`;
  const article = await publishArticle(api, author, {
    title,
    body: longText(end),
  });
  await awaitOnTimeline(request, reader, article.id);

  await signIn(page, reader);
  await navigation(page, "Timeline").click();
  const shown = card(page, title);
  await expect(shown.getByText("Article", { exact: true })).toBeVisible();
  await expect(shown.getByText("3 min read")).toBeVisible();
  await expect(page.getByText(end)).toHaveCount(0);
  await shown.getByRole("link", { name: /^Read more/ }).click();

  await expect(page).toHaveURL(addressOf(author, article));
  await expect(
    page.getByRole("heading", { level: 1, name: title }),
  ).toBeVisible();
  await expect(page.getByText(end)).toBeVisible();
  await expect(page.getByText(/^Updated /)).toHaveCount(0);
  // A reader has none of the owner's actions.
  await expectMenuItem(page, "Post actions", "Edit", false);
  await expectMenuItem(page, "Post actions", "Report", true);

  const words = `A reply ${randomUUID()}`;
  await page.getByLabel("Reply to Article Author").fill(words);
  await page.getByRole("button", { name: "Reply", exact: true }).click();
  // The field empties once the API has stored the reply.
  await expect(page.getByLabel("Reply to Article Author")).toHaveValue("");
  await expect(page.getByText(words)).toBeVisible();
  // The workers count the reply.
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("tab", { name: "Replies (1)" })).toBeVisible({
      timeout: 2_000,
    });
  }).toPass({ timeout: 30_000 });
  await page
    .getByRole("link", { name: /ago|now|second|minute/ })
    .last()
    .click();
  await expect(page).toHaveURL(
    new RegExp(`^${addressOf(author, article)}/replies/[0-9a-z]{40}$`),
  );
  await expect(page.getByText(words)).toBeInViewport();
});

test("a profile's Articles tab, and Unpublish from the owner's menu (ART-UI-008, ART-RD-006)", async ({
  page,
  browser,
  request,
}) => {
  const author = await cast.silver("sgp", "Article Author");
  const reader = await cast.user("sgp", "Article Reader");
  await follow(request, reader, author);
  const api = articlesOf(request, author);
  const title = `Tabs ${randomUUID()}`;
  const article = await publishArticle(api, author, { title });
  await awaitOnTimeline(request, reader, article.id);

  const other = await browser.newContext();
  try {
    const readerPage = await other.newPage();
    await signIn(readerPage, reader);
    await navigation(readerPage, "Timeline").click();
    await card(readerPage, title)
      .getByRole("link", { name: "Article Author" })
      .click();
    await readerPage.getByRole("tab", { name: "Articles" }).click();
    await expect(readerPage).toHaveURL(/\?tab=articles$/);
    await card(readerPage, title).getByRole("link", { name: title }).click();
    await expect(readerPage).toHaveURL(addressOf(author, article));

    await signIn(page, author);
    await navigation(page, "Timeline").click();
    await card(page, title)
      .getByRole("link", { name: "Article Author" })
      .click();
    await page.getByRole("tab", { name: "Articles" }).click();
    const own = card(page, title);
    await expectMenuItem(own, "Post actions", "Edit", true);
    await expectMenuItem(own, "Post actions", "Remove", false);
    await chooseMenuItem(own, "Post actions", "Unpublish");
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("return when you publish it again");
    await dialog.getByRole("button", { name: "Unpublish" }).click();
    await expect(page.getByText("Article unpublished")).toBeVisible();
    await expect(page.getByText("No Articles yet.")).toBeVisible();
    // Nothing kept from before shows the Article again.
    await navigation(page, "Timeline").click();
    await expect(page).toHaveURL(`${HUB_PORTAL}/timeline`);
    await expect(page.getByRole("heading", { name: title })).toHaveCount(0);

    await readerPage.reload();
    await expect(readerPage.getByText("Article not found")).toBeVisible();
    await expect(readerPage.getByRole("heading", { name: title })).toHaveCount(
      0,
    );
  } finally {
    await other.close();
  }
});

test("an Article opens by handle, alias, and post ID, and follows its slug (ART-SLG-003 to ART-SLG-005, ART-UI-012)", async ({
  page,
  request,
}) => {
  const author = await cast.silver("sgp", "Article Author");
  const reader = await cast.user("usa1", "Article Reader");
  const hub = new HubAPI(request, author.tenant);
  const alias = `alias-${randomUUID().replaceAll("-", "").slice(0, 18)}`;
  const claim = await hub.setAlias(
    { profile_alias: alias },
    { token: author.token, idempotencyKey: cast.key(author) },
  );
  expect(claim.status(), await claim.text()).toBe(202);
  const operation = (await claim.json()) as { operation_id: string };
  await expect
    .poll(
      async () =>
        (
          (await (
            await hub.operationStatus(operation, author.token)
          ).json()) as OperationStatus
        ).state,
      { timeout: 30_000 },
    )
    .toBe("succeeded");
  const api = articlesOf(request, author);
  const title = `Addresses ${randomUUID()}`;
  const article = await publishArticle(api, author, { title });
  const heading = page.getByRole("heading", { level: 1, name: title });

  await signIn(page, reader);
  await page.goto(addressOf(author, article));
  await expect(heading).toBeVisible();

  const byAlias = `${HUB_PORTAL}/u/${alias}/articles/${article.slug}`;
  await page.goto(byAlias);
  await expect(heading).toBeVisible();
  await expect(page).toHaveURL(byAlias);

  const byID = `${HUB_PORTAL}/u/${author.handle}/posts/${article.id}`;
  await page.goto(`${byID}?tab=quotes`);
  await expect(page).toHaveURL(`${addressOf(author, article)}?tab=quotes`);
  await expect(page.getByRole("tab", { name: /^Quotes/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  const replies = new HubRepliesAPI(new HubAPI(request, reader.tenant));
  const replied = await replies.reply(
    { owner: author.handle, post_id: article.id, body: "Noted." },
    reader.token,
    cast.key(reader),
  );
  expect([200, 201, 202]).toContain(replied.status());
  const replyID = "0".repeat(40);
  await page.goto(`${byID}/replies/${replyID}`);
  await expect(page).toHaveURL(
    `${addressOf(author, article)}/replies/${replyID}`,
  );

  // A second version shows that the Article changed.
  const saved = await expectStatus(
    await api.autosave(
      {
        article_id: article.id,
        revision: article.revision,
        title,
        body: "Newer words.",
      },
      author.token,
    ),
  );
  await expectStatus(
    await api.saveVersion(
      { article_id: article.id, revision: saved.revision },
      author,
    ),
  );
  await page.goto(addressOf(author, article));
  await expect(page.getByText("Newer words.")).toBeVisible();
  await expect(page.getByText(/^Updated /)).toBeVisible();

  const renamed = { ...article, slug: `renamed-${randomUUID()}` };
  await expectStatus(
    await api.setSlug(
      { article_id: article.id, slug: renamed.slug },
      author.token,
    ),
  );
  await page.goto(addressOf(author, article));
  await expect(page.getByText("Article not found")).toBeVisible();
  await page.goto(byID);
  await expect(page).toHaveURL(addressOf(author, renamed));
  await expect(heading).toBeVisible();

  await expectNoContent(
    await api.unpublish({ article_id: article.id }, author.token),
  );
  await page.reload();
  await expect(page.getByText("Article not found")).toBeVisible();
});

test("a quote of an Article from another region shows it in the embed, and a Repeat shows its card (ART-QTE-001)", async ({
  page,
  request,
}) => {
  const author = await cast.silver("sgp", "Far Author");
  const quoter = await cast.user("usa1", "Near Quoter");
  const title = `Embedded ${randomUUID()}`;
  const article = await publishArticle(articlesOf(request, author), author, {
    title,
    body: longText("End."),
  });
  await follow(request, quoter, author);
  await awaitOnTimeline(request, quoter, article.id);
  const words = `Worth reading ${randomUUID()}`;
  const quotes = new HubQuotesAPI(new HubAPI(request, quoter.tenant));
  const quoted = await quotes.create(
    {
      target: {
        type: "timeline_post",
        owner: author.handle,
        post_id: article.id,
      },
      body: words,
    },
    quoter,
  );
  expect(quoted.status(), await quoted.text()).toBe(201);

  await signIn(page, quoter);
  await navigation(page, "Timeline").click();
  const quote = page.locator(".ant-card").filter({ hasText: words }).first();
  const embed = quote.getByRole("group", { name: "Quoted item" });
  await expect(embed.getByRole("heading", { name: title })).toBeVisible();
  await expect(embed.getByText("Article", { exact: true })).toBeVisible();
  await expect(
    embed.getByRole("button", { name: "Repeat or quote" }),
  ).toHaveCount(0);

  // The card of the Article itself, not the quote that holds it.
  const original = page
    .locator(".ant-card")
    .filter({ hasNotText: words })
    .filter({ has: page.getByRole("heading", { name: title }) })
    .filter({ has: page.getByRole("button", { name: "Repeat or quote" }) });
  await original.getByRole("button", { name: "Repeat or quote" }).click();
  await page.getByRole("menuitem", { name: "Repeat", exact: true }).click();
  await expect(page.getByText("Repeated", { exact: true })).toBeVisible();
  await page.goto(`${HUB_PORTAL}/u/${quoter.handle}?tab=posts`);
  await expect(async () => {
    await page.reload();
    await expect(page.getByText("You repeated")).toBeVisible({
      timeout: 2_000,
    });
  }).toPass({ timeout: 30_000 });
  const repeated = page
    .locator(".ant-card")
    .filter({ hasText: "You repeated" })
    .first();
  await expect(repeated.getByRole("heading", { name: title })).toBeVisible();

  await embed.getByRole("link", { name: /^Read more/ }).click();
  await expect(page).toHaveURL(addressOf(author, article));
});

test("the author edits from the Article page, and an empty Articles tab leads to writing (ART-UI-012)", async ({
  page,
  request,
}) => {
  const author = await cast.silver("sgp", "Article Author");
  const title = `Owned ${randomUUID()}`;
  await signIn(page, author);
  await navigation(page, "My profile").click();
  await page.getByRole("link", { name: "View my profile" }).click();
  await page.getByRole("tab", { name: "Articles" }).click();
  await expect(page.getByText("No Articles yet.")).toBeVisible();
  await page.getByRole("link", { name: "Write an Article" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/articles`);

  const article = await publishArticle(articlesOf(request, author), author, {
    title,
  });
  await page.goto(addressOf(author, article));
  await chooseMenuItem(page, "Post actions", "Edit");
  await expect(page).toHaveURL(`${HUB_PORTAL}/articles/${article.id}/edit`);
});

test("an image that fails to load reads the Article again once (ART-IMG-007)", async ({
  page,
  request,
}) => {
  const author = await cast.silver("sgp", "Article Author");
  const api = articlesOf(request, author);
  const image = await expectImage(
    await api.upload("image/png", makePNG(32, 32), {
      token: author.token,
      idempotencyKey: hubIdempotencyKey(),
    }),
  );
  const article = await publishArticle(api, author, {
    body: `![A square](article-image:${image.image_id})`,
  });

  await signIn(page, author);
  let reads = 0;
  page.on("request", (sent) => {
    if (sent.url().endsWith("/api/hub/articles/get")) reads += 1;
  });
  await page.route(/media\.[a-z0-9]+\.localhost/, (route) => route.abort());
  await page.goto(addressOf(author, article));
  await expect.poll(() => reads).toBe(2);
  await expect(page.getByRole("img", { name: "A square" })).toBeAttached();
  // The second failure asks for nothing.
  await page.waitForLoadState("networkidle");
  expect(reads).toBe(2);
});
