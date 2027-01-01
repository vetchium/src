import { randomUUID } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import { MaxImageBytes, MaxImages } from "typespec/hub/articles/articles";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import {
  expectArticleList,
  expectMyArticle,
  expectStatus,
  HubArticlesAPI,
  publishArticle,
} from "../lib/hub-articles.ts";
import { Cast, type PostUser, routeTestKeys } from "../lib/hub-posts.ts";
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
    /\/api\/hub\/articles\/(create|save-version|upload-image)$/,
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

const titleField = (page: Page) => page.getByLabel("Title", { exact: true });
const textField = (page: Page) => page.getByLabel("Text", { exact: true });
const saved = (page: Page) => page.getByText(/^Saved \d/);
const button = (page: Page | Locator, name: string) =>
  page.getByRole("button", { name, exact: true });

/** A Silver author with a draft, on its editor, reached by clicks. */
async function openDraft(
  page: Page,
  request: APIRequestContext,
  content: { title: string; body: string },
) {
  const author = await cast.silver("sgp", "Editor Author");
  const api = articlesOf(request, author);
  const created = await expectMyArticle(await api.create({}, author), 201);
  await expectStatus(
    await api.autosave(
      { article_id: created.article_id, revision: 1, ...content },
      author.token,
    ),
  );
  await signIn(page, author);
  await navigation(page, "Articles").click();
  await page.getByRole("link", { name: content.title, exact: true }).click();
  await expect(titleField(page)).toHaveValue(content.title);
  return { author, api, id: created.article_id };
}

async function mine(api: HubArticlesAPI, author: PostUser, id: string) {
  return expectMyArticle(await api.getMine({ article_id: id }, author.token));
}

test("Home to the editor: New article is two clicks, and typing is saved (ART-UI-002, ART-UI-003)", async ({
  page,
  request,
}) => {
  const author = await cast.silver("sgp", "Editor Author");
  await signIn(page, author);
  await navigation(page, "Articles").click();
  await expect(page.getByText("No drafts.")).toBeVisible();
  await button(page, "New article").first().click();
  await expect(page).toHaveURL(/\/articles\/[0-9a-z]{40}\/edit$/);
  await expect(page.getByText("Draft", { exact: true })).toBeVisible();

  const title = `Typed ${randomUUID()}`;
  await titleField(page).fill(title);
  await textField(page).pressSequentially("First words.");
  await expect(page.getByText("Saving", { exact: true })).toBeVisible();
  await expect(saved(page)).toBeVisible({ timeout: 10_000 });
  await page.reload();
  await expect(titleField(page)).toHaveValue(title);
  await expect(textField(page)).toHaveValue("First words.");

  await navigation(page, "Articles").click();
  await expect(page.getByRole("tab", { name: "Draft (1)" })).toBeVisible();
  await expect(
    page.getByRole("link", { name: title, exact: true }),
  ).toBeVisible();
});

test("the editor opens while something waits on the author", async ({
  page,
  request,
}) => {
  // The shell then prefixes the title with a count, beside the page's title.
  await page.route("**/api/hub/my-application-counts", (route) =>
    route.fulfill({ json: { active: 1, closed: 0, awaiting_answer: 2 } }),
  );
  const title = `Waiting ${randomUUID().slice(0, 8)}`;

  await openDraft(page, request, { title, body: "Some words." });

  await expect(page).toHaveTitle(`(2) ${title} | Vetchium`);
  await textField(page).fill("More words.");
  await expect(saved(page)).toBeVisible({ timeout: 10_000 });
});

test("a text that cannot render shows its source and keeps the editor working (ART-MD-006)", async ({
  page,
  request,
}) => {
  const body = ">".repeat(20_000);
  await openDraft(page, request, { title: "Too deep", body });

  const preview = page.getByRole("region", { name: "Preview" });
  await expect(preview).toHaveText(body);
  await expect(textField(page)).toHaveValue(body);

  // A text that renders replaces it.
  await textField(page).fill("**Better**");
  await expect(preview.locator("strong")).toHaveText("Better");
  await expect(saved(page)).toBeVisible({ timeout: 10_000 });
});

test("the toolbar formats the selection and the preview follows (ART-UI-002)", async ({
  page,
  request,
}) => {
  await openDraft(page, request, {
    title: `Format ${randomUUID()}`,
    body: "word",
  });
  await textField(page).selectText();
  await button(page, "Bold").click();
  await expect(textField(page)).toHaveValue("**word**");
  const preview = page.getByRole("region", { name: "Preview" });
  await expect(preview.locator("strong")).toHaveText("word");
  // The toolbar keeps the browser's undo history.
  await textField(page).press("ControlOrMeta+z");
  await expect(textField(page)).toHaveValue("word");
  await page.setViewportSize({ width: 390, height: 800 });
  await expect(preview).toHaveCount(0);
  await page.getByText("Preview", { exact: true }).click();
  await expect(preview.getByText("word")).toBeVisible();
  await expect(textField(page)).toBeHidden();
});

test("a lost connection shows Not saved with Retry, and leaving is blocked (ART-UI-003)", async ({
  page,
  request,
}) => {
  const { author, api, id } = await openDraft(page, request, {
    title: `Offline ${randomUUID()}`,
    body: "Before.",
  });
  await page.route("**/api/hub/articles/autosave", (route) => route.abort());
  await textField(page).fill("Typed while offline.");
  await expect(page.getByText("Not saved", { exact: true })).toBeVisible({
    timeout: 10_000,
  });
  await navigation(page, "Home").click();
  const leave = page.getByRole("dialog", { name: "Leave without saving?" });
  await expect(leave).toBeVisible();
  await button(leave, "Keep editing").click();
  await expect(textField(page)).toHaveValue("Typed while offline.");

  await page.unroute("**/api/hub/articles/autosave");
  await button(page, "Retry").click();
  await expect(saved(page)).toBeVisible();
  expect((await mine(api, author, id)).body).toBe("Typed while offline.");
  await navigation(page, "Home").click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
});

test("an answer that was lost is no conflict (ART-UI-004)", async ({
  page,
  request,
}) => {
  const { author, api, id } = await openDraft(page, request, {
    title: `Lost ${randomUUID()}`,
    body: "Before.",
  });
  // The API stores the text, and the page never hears of it.
  await page.route("**/api/hub/articles/autosave", async (route) => {
    await route.fetch();
    await route.abort();
  });
  await textField(page).fill("Stored once.");
  await expect(page.getByText("Not saved", { exact: true })).toBeVisible({
    timeout: 10_000,
  });
  await page.unroute("**/api/hub/articles/autosave");
  await textField(page).fill("Stored once, and more.");
  await expect(saved(page)).toBeVisible({ timeout: 10_000 });
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect((await mine(api, author, id)).body).toBe("Stored once, and more.");
});

test("a change from a second page stops autosave until the author chooses (ART-UI-004)", async ({
  page,
  context,
  browser,
  request,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const { author, api, id } = await openDraft(page, request, {
    title: `Conflict ${randomUUID()}`,
    body: "Shared start.",
  });
  const elsewhere = await browser.newContext();
  try {
    const second = await elsewhere.newPage();
    await signIn(second, author);
    await second.goto(`${HUB_PORTAL}/articles/${id}/edit`);
    await textField(second).fill("From the other device.");
    await expect(saved(second)).toBeVisible();
    await expect
      .poll(async () => (await mine(api, author, id)).body)
      .toBe("From the other device.");
  } finally {
    await elsewhere.close();
  }
  await textField(page).fill("From this page.");
  const dialog = page.getByRole("dialog", {
    name: "This Article changed in another tab or device",
  });
  await expect(dialog).toBeVisible({ timeout: 10_000 });
  await page.keyboard.press("Escape");
  await expect(dialog).toBeVisible();
  await button(dialog, "Copy my text").click();
  await expect(page.getByText("Copied", { exact: true })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain(
    "From this page.",
  );
  expect((await mine(api, author, id)).body).toBe("From the other device.");
  await button(dialog, "Load the newer text").click();
  await expect(dialog).toBeHidden();
  await expect(textField(page)).toHaveValue("From the other device.");
  await expect(saved(page)).toBeVisible();
});

test("publish with the proposed address, save a version, discard, and restore (ART-UI-005, ART-UI-006, ART-UI-010)", async ({
  page,
  request,
}) => {
  const word = randomUUID().slice(0, 8);
  const { author, api, id } = await openDraft(page, request, {
    title: `My first post ${word}`,
    body: "One.",
  });
  await button(page, "Publish").click();
  const dialog = page.getByRole("dialog", { name: "Publish this Article" });
  await expect(dialog.getByLabel("Address")).toHaveValue(
    `my-first-post-${word}`,
  );
  await expect(dialog).toContainText(
    `${HUB_PORTAL}/u/${author.handle}/articles/my-first-post-${word}`,
  );
  await expect(dialog.getByLabel("Allow replies")).toBeChecked();
  await button(dialog, "Publish").click();
  await expect(page.getByText("Published", { exact: true })).toBeVisible();
  expect((await mine(api, author, id)).state).toBe("published");

  await textField(page).fill("Two.");
  const notice = page.getByText("Readers see the last saved version");
  await expect(notice).toBeVisible();
  await button(page, "Save version and update").click();
  await expect(page.getByText("Version 2 saved")).toBeVisible();
  await expect(notice).toBeHidden();
  expect((await mine(api, author, id)).latest_version).toBe(2);

  await textField(page).fill("Three, not for readers.");
  await expect(notice).toBeVisible();
  await button(page, "Discard changes").click();
  await button(page.getByRole("dialog"), "Discard changes").click();
  await expect(textField(page)).toHaveValue("Two.");
  await expect(notice).toBeHidden();

  await textField(page).fill("Four, in no version.");
  await button(page, "Versions").click();
  const drawer = page.getByRole("dialog", { name: "Versions" });
  await drawer.getByRole("button", { name: /^Version 1:/ }).click();
  const version = page.getByRole("dialog", { name: "Version 1" });
  await expect(version.getByText("One.")).toBeVisible();
  await button(version, "Restore").click();
  const ask = page.getByRole("dialog", { name: "Restore this version?" });
  await button(ask, "Restore").click();
  await expect(textField(page)).toHaveValue("One.");
  await expect(saved(page)).toBeVisible();
  await expect(notice).toBeVisible();
  expect((await mine(api, author, id)).body).toBe("One.");

  await page.getByRole("link", { name: "View Article" }).click();
  await expect(page.getByText("Two.")).toBeVisible();
});

test("a taken address, and the warning for a published one (ART-UI-006, ART-UI-007)", async ({
  page,
  request,
}) => {
  const { author, api } = await openDraft(page, request, {
    title: `Address ${randomUUID()}`,
    body: "Words.",
  });
  const other = await publishArticle(api, author);
  await button(page, "Set address").click();
  const dialog = page.getByRole("dialog", { name: "Article address" });
  await dialog.getByLabel("Address").fill("two  words");
  await expect(
    dialog.getByText("Use lowercase letters, digits", { exact: false }),
  ).toBeVisible();
  await expect(button(dialog, "Save address")).toBeDisabled();
  await dialog.getByLabel("Address").fill(other.slug);
  await button(dialog, "Save address").click();
  await expect(
    dialog.getByText("Another of your Articles has that address", {
      exact: false,
    }),
  ).toBeVisible();
  const slug = `mine-${randomUUID()}`;
  await dialog.getByLabel("Address").fill(slug);
  await expect(
    dialog.getByText("Old links to this Article stop working."),
  ).toHaveCount(0);
  await button(dialog, "Save address").click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText(slug, { exact: true })).toBeVisible();

  await button(page, "Publish").click();
  await button(page.getByRole("dialog"), "Publish").click();
  await expect(page.getByText("Published", { exact: true })).toBeVisible();
  await button(page, "Change address").click();
  await dialog.getByLabel("Address").fill(`new-${randomUUID()}`);
  await expect(
    dialog.getByText("Old links to this Article stop working."),
  ).toBeVisible();
});

test("an image enters by the toolbar and by paste (ART-UI-009)", async ({
  page,
  request,
}) => {
  const { author, api, id } = await openDraft(page, request, {
    title: `Images ${randomUUID()}`,
    body: "Text. ",
  });
  await textField(page).press("ControlOrMeta+End");
  const chooser = page.waitForEvent("filechooser");
  await button(page, "Image").click();
  await (await chooser).setFiles({
    name: "one.png",
    mimeType: "image/png",
    buffer: makePNG(40, 30),
  });
  await expect(textField(page)).toHaveValue(
    /^Text\. !\[\]\(article-image:[0-9a-f-]{36}\)$/,
  );
  await expect(page.getByText("1 of 25 images")).toBeVisible();
  // The caret waits where the description belongs.
  await page.keyboard.type("A first square");
  await expect(textField(page)).toHaveValue(/!\[A first square\]\(/);
  const preview = page.getByRole("region", { name: "Preview" });
  await expect(
    preview.getByRole("img", { name: "A first square" }),
  ).toBeVisible();

  await textField(page).press("ControlOrMeta+End");
  await textField(page).evaluate((field, base64) => {
    const bytes = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
    const data = new DataTransfer();
    data.items.add(new File([bytes], "two.png", { type: "image/png" }));
    field.dispatchEvent(
      new ClipboardEvent("paste", {
        clipboardData: data,
        bubbles: true,
        cancelable: true,
      }),
    );
  }, makePNG(20, 20).toString("base64"));
  await expect(page.getByText("2 of 25 images")).toBeVisible();
  await expect(preview.locator("img")).toHaveCount(2);
  await expect(saved(page)).toBeVisible({ timeout: 10_000 });
  expect((await mine(api, author, id)).images).toHaveLength(2);

  await textField(page).evaluate((field) => {
    const data = new DataTransfer();
    data.items.add(new File(["x"], "note.txt", { type: "text/plain" }));
    field.dispatchEvent(
      new DragEvent("drop", {
        dataTransfer: data,
        bubbles: true,
        cancelable: true,
      }),
    );
  });
  await expect(
    page.getByText("Only JPEG and PNG images can be added."),
  ).toBeVisible();
});

test("refusals keep the text: a blank Article, and an image that is none", async ({
  page,
  request,
}) => {
  await openDraft(page, request, {
    title: `Refused ${randomUUID()}`,
    body: "",
  });
  await button(page, "Publish").click();
  const dialog = page.getByRole("dialog", { name: "Publish this Article" });
  await button(dialog, "Publish").click();
  await expect(
    dialog.getByText("Add these before readers see the Article: text.", {
      exact: false,
    }),
  ).toBeVisible();
  await button(dialog, "Cancel").click();

  const chooser = page.waitForEvent("filechooser");
  await button(page, "Image").click();
  await (await chooser).setFiles({
    name: "broken.png",
    mimeType: "image/png",
    buffer: Buffer.from("not a picture"),
  });
  await expect(
    page.getByText("Use a JPEG or still PNG", { exact: false }),
  ).toBeVisible();
  await expect(textField(page)).toHaveValue("");

  await titleField(page).fill("t".repeat(201));
  await expect(page.getByText("A title can have 200 characters.")).toBeVisible({
    timeout: 10_000,
  });
  await expect(page.getByText("Not saved", { exact: true })).toBeVisible();
});

test("unpublish, publish again, and delete (ART-UI-008)", async ({
  page,
  request,
}) => {
  const author = await cast.silver("sgp", "Editor Author");
  const api = articlesOf(request, author);
  const title = `Withdrawn ${randomUUID()}`;
  await publishArticle(api, author, { title });
  await signIn(page, author);
  await navigation(page, "Articles").click();
  await page.getByRole("tab", { name: "Published (1)", exact: true }).click();
  await page.getByRole("link", { name: `Edit: ${title}` }).click();

  await button(page, "Unpublish").click();
  const ask = page.getByRole("dialog", { name: "Unpublish this Article?" });
  await expect(ask).toContainText("return when you publish it again");
  await button(ask, "Unpublish").click();
  await expect(page.getByText("Unpublished", { exact: true })).toBeVisible();

  await button(page, "Publish").click();
  const dialog = page.getByRole("dialog", { name: "Publish this Article" });
  // The post keeps its reply setting.
  await expect(dialog.getByLabel("Allow replies")).toHaveCount(0);
  await button(dialog, "Publish").click();
  await expect(page.getByText("Published", { exact: true })).toBeVisible();

  await button(page, "Delete").click();
  const confirm = page.getByRole("dialog", { name: "Delete this Article?" });
  await expect(confirm).toContainText("cannot be undone");
  await button(confirm, "Delete").click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/articles`);
  await expect(
    page.getByRole("tab", { name: "Published (0)", exact: true }),
  ).toBeVisible();
  const left = await expectArticleList(await api.listMine({}, author.token));
  expect(left.articles).toHaveLength(0);
});

test("below Silver the Articles can be viewed, unpublished, and deleted, not edited (ART-UI-011)", async ({
  page,
  request,
}) => {
  const author = await cast.silver("sgp", "Former Author");
  const api = articlesOf(request, author);
  const title = `Kept ${randomUUID()}`;
  await publishArticle(api, author, { title });
  const draft = `Draft kept ${randomUUID()}`;
  await expectMyArticle(await api.create({ title: draft }, author), 201);
  await cast.downgrade(author);

  await signIn(page, author);
  await navigation(page, "Articles").click();
  await expect(
    page.getByText("Writing Articles needs the Silver plan"),
  ).toBeVisible();
  await expect(button(page, "New article")).toHaveCount(0);
  await page.getByRole("link", { name: draft }).click();
  await expect(textField(page)).toHaveAttribute("readonly", "");
  await expect(titleField(page)).toHaveAttribute("readonly", "");
  await expect(button(page, "Publish")).toHaveCount(0);
  await expect(button(page, "Bold")).toHaveCount(0);
  await expect(button(page, "Delete")).toBeVisible();

  await navigation(page, "Articles").click();
  await page.getByRole("tab", { name: "Published (1)", exact: true }).click();
  await expect(page.getByRole("link", { name: `Edit: ${title}` })).toHaveCount(
    0,
  );
  await expect(
    page.getByRole("link", { name: `View: ${title}` }),
  ).toBeVisible();
  await button(page, "Unpublish").click();
  await button(page.getByRole("dialog"), "Unpublish").click();
  await expect(
    page.getByRole("tab", { name: "Published (0)", exact: true }),
  ).toBeVisible();
  await page.getByRole("tab", { name: "Unpublished (1)" }).click();
  await button(page, "Delete").click();
  await button(page.getByRole("dialog"), "Delete").click();
  await expect(page.getByText("Nothing unpublished.")).toBeVisible();
});

test("an unknown Article says so", async ({ page }) => {
  const author = await cast.silver("sgp", "Editor Author");
  await signIn(page, author);
  await page.goto(
    `${HUB_PORTAL}/articles/${hubIdempotencyKey().slice(0, 8)}/edit`,
  );
  await expect(page.getByRole("alert")).toBeVisible();
  await page.goto(`${HUB_PORTAL}/articles/${"0".repeat(40)}/edit`);
  await expect(page.getByText("Article not found")).toBeVisible();
});

test("limits are counted and refused before they are passed (ART-LIM-001, ART-UI-009)", async ({
  page,
  request,
}) => {
  const named = Array.from(
    { length: MaxImages },
    () => `![x](article-image:${randomUUID()})`,
  ).join("\n");
  await openDraft(page, request, {
    title: `Limits ${randomUUID()}`,
    body: named,
  });
  await expect(page.getByText("25 of 25 images")).toBeVisible();
  const choose = async (name: string, buffer: Buffer) => {
    const chooser = page.waitForEvent("filechooser");
    await button(page, "Image").click();
    await (await chooser).setFiles({ name, mimeType: "image/png", buffer });
  };
  await choose("one.png", makePNG(20, 20));
  await expect(page.getByText("A text can have 25 images.")).toBeVisible();
  await expect(textField(page)).toHaveValue(named);

  await choose("huge.png", Buffer.alloc(MaxImageBytes + 1));
  await expect(page.getByText("The image is larger than 8 MiB.")).toBeVisible();

  await expect(page.getByText(/of 200,000 characters/)).toHaveCount(0);
  await textField(page).fill("a".repeat(190_000));
  await expect(page.getByText("190,000 of 200,000 characters")).toBeVisible();
  await titleField(page).fill("t".repeat(181));
  await expect(page.getByText("181 of 200 characters")).toBeVisible();
});

test("the limit of Articles warns, then refuses New article", async ({
  page,
  request,
}) => {
  const author = await cast.silver("sgp", "Editor Author");
  await signIn(page, author);
  // Two hundred Articles are not worth making for a message.
  let drafts = 160;
  await page.route("**/api/hub/articles/count-mine", (route) =>
    route.fulfill({
      json: { draft: drafts, published: 0, unpublished: 0, limit: 200 },
      headers: { "access-control-allow-origin": HUB_PORTAL },
    }),
  );
  await navigation(page, "Articles").click();
  await expect(page.getByText("160 of 200 Articles used.")).toBeVisible();
  await expect(button(page, "New article").first()).toBeEnabled();
  drafts = 200;
  await page.reload();
  await expect(
    page.getByText("200 of 200 Articles used. Delete one to write another."),
  ).toBeVisible();
  await expect(button(page, "New article").first()).toBeDisabled();
});

test("an upload shows its place and holds back publishing (ART-UI-009)", async ({
  page,
  request,
}) => {
  await openDraft(page, request, {
    title: `Uploading ${randomUUID()}`,
    body: "",
  });
  let release = () => {};
  const released = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/api/hub/articles/upload-image", async (route) => {
    await released;
    await route.fallback();
  });
  const chooser = page.waitForEvent("filechooser");
  await button(page, "Image").click();
  await (await chooser).setFiles({
    name: "one.png",
    mimeType: "image/png",
    buffer: makePNG(20, 20),
  });
  await expect(textField(page)).toHaveValue(/^!\[Uploading image\]/);
  await expect(button(page, "Publish")).toBeDisabled();
  await expect(
    page.getByText("Wait for the image upload to finish."),
  ).toBeVisible();
  release();
  await expect(textField(page)).toHaveValue(/^!\[\]\(article-image:/);
  await expect(button(page, "Publish")).toBeEnabled();
});

test("tags are part of the working copy (ART-UI-002)", async ({
  page,
  request,
}) => {
  const { author, api, id } = await openDraft(page, request, {
    title: `Tagged ${randomUUID()}`,
    body: "Words.",
  });
  await page.getByRole("combobox", { name: "Tags" }).click();
  await page.locator(".ant-select-item-option").first().click();
  await page.keyboard.press("Escape");
  await expect
    .poll(async () => (await mine(api, author, id)).tags?.length, {
      timeout: 15_000,
    })
    .toBe(1);
});

test("a published Article refuses a version without a title (ART-VER-003)", async ({
  page,
  request,
}) => {
  const { author, api, id } = await openDraft(page, request, {
    title: `Blanked ${randomUUID()}`,
    body: "Words.",
  });
  await button(page, "Publish").click();
  await button(page.getByRole("dialog"), "Publish").click();
  await expect(page.getByText("Published", { exact: true })).toBeVisible();
  await titleField(page).fill("");
  await button(page, "Save version and update").click();
  await expect(
    page.getByText("Add these before readers see the Article: title."),
  ).toBeVisible();
  expect((await mine(api, author, id)).latest_version).toBe(1);
});

test("a plan lost while writing keeps the text and names the reason (ART-GEN-003)", async ({
  page,
  request,
}) => {
  const { author, api, id } = await openDraft(page, request, {
    title: `Lapsed ${randomUUID()}`,
    body: "Before.",
  });
  await cast.downgrade(author);
  await textField(page).fill("After the plan ended.");
  await expect(page.getByText("Not saved", { exact: true })).toBeVisible({
    timeout: 10_000,
  });
  await expect(
    page.getByRole("alert").filter({ hasText: /plan/i }),
  ).toHaveCount(1);
  await expect(textField(page)).toHaveValue("After the plan ended.");
  expect((await mine(api, author, id)).body).toBe("Before.");
});
