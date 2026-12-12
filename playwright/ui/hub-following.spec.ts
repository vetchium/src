import { randomUUID } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { HubBlocksAPI } from "../lib/hub-blocks.ts";
import {
  expectFollowing,
  expectState,
  HubFollowsAPI,
} from "../lib/hub-follows.ts";
import { routeTestKeys } from "../lib/hub-posts.ts";
import { login } from "../lib/hub-signup.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import {
  chooseRegion,
  expect,
  type HubTestUser,
  regionPicker,
  test,
} from "../lib/region-ui.ts";

const blockedLine = "You can't follow, reply to, or quote this user";

async function signIn(page: Page, user: HubTestUser): Promise<void> {
  await routeTestKeys(page, user, /\/api\/hub\/follows\/follow$/);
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
  follows: HubFollowsAPI;
  blocks: HubBlocksAPI;
}

async function session(
  request: APIRequestContext,
  user: HubTestUser,
): Promise<Session> {
  const hub = new HubAPI(request, user.tenant);
  return {
    user,
    token: await login(request, user.tenant, user.email, user.password),
    follows: new HubFollowsAPI(hub),
    blocks: new HubBlocksAPI(hub),
  };
}

/** A lower-case word no other test's user carries. */
function word(): string {
  return `zq${randomUUID().replaceAll("-", "").slice(0, 12)}`;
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

function navigation(page: Page, name: string): Locator {
  return page.getByRole("menuitem", { name: new RegExp(`(^| )${name}$`) });
}

function searchBox(page: Page): Locator {
  return page.getByRole("textbox", { name: "Name or address" });
}

/** The result or following-list row that shows `text`. */
function row(page: Page, text: string): Locator {
  return page.getByRole("listitem").filter({ hasText: text });
}

async function search(page: Page, text: string): Promise<void> {
  await searchBox(page).fill(text);
}

async function openFollowing(page: Page): Promise<void> {
  await navigation(page, "Following").click();
  await expect(page).toHaveURL(new RegExp(`^${HUB_PORTAL}/following`));
  await expect(
    page.getByRole("heading", { name: "Following", level: 1 }),
  ).toBeVisible();
}

async function expectNoHorizontalScroll(page: Page): Promise<void> {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

test.describe.configure({ timeout: 90_000 });

test("Home reaches Following through the sidebar, which marks it, and the list shows a followed user who can be unfollowed (PST-UI-008, PST-UI-033)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  const other = await session(request, await hubUser("sgp"));
  await follow(me, other);
  await signIn(page, me.user);

  await openFollowing(page);
  await expect(navigation(page, "Following")).toHaveClass(
    /ant-menu-item-selected/,
  );
  await expect(page.getByText("Type at least 2 characters")).toBeVisible();
  await expect(page.getByText("1 following")).toBeVisible();
  await expect(
    page
      .getByRole("listitem")
      .getByRole("link", { name: `@${other.user.handle}` }),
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

test("a search by name or handle finds the user, and Follow and Unfollow on the result change it and the list (PST-UI-033, PST-UI-011)", async ({
  page,
  request,
  hubUser,
}) => {
  const token = word();
  const me = await session(request, await hubUser("sgp"));
  const other = await session(
    request,
    await hubUser("sgp", { displayName: `${token} Searchable` }),
  );
  await signIn(page, me.user);
  await openFollowing(page);

  await search(page, token.toUpperCase());
  const result = row(page, `${token} Searchable`);
  await expect(result).toBeVisible();
  await expect(
    result.getByRole("link", { name: `@${other.user.handle}` }),
  ).toHaveAttribute("href", `/u/${other.user.handle}`);
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/following?region=sgp&q=${token.toUpperCase()}`,
  );

  await result.getByRole("button", { name: "Follow", exact: true }).click();
  await expect(
    page.getByText(`You follow @${other.user.handle}.`),
  ).toBeVisible();
  await expect(
    result.getByRole("button", { name: "Unfollow", exact: true }),
  ).toBeVisible();
  // The following list refreshes and counts the user.
  await expect(page.getByText("1 following")).toBeVisible();
  await expect(
    page.getByRole("button", { name: `Unfollow @${other.user.handle}` }),
  ).toBeVisible();

  await result.getByRole("button", { name: "Unfollow", exact: true }).click();
  await expect(
    result.getByRole("button", { name: "Follow", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("You don't follow anyone yet")).toBeVisible();

  // The handle finds the same user.
  await search(page, other.user.handle.slice(0, 10));
  await expect(row(page, `${token} Searchable`)).toBeVisible();
});

test("a search in another region finds a user homed there, and following that user works", async ({
  page,
  request,
  hubUser,
}) => {
  const token = word();
  const me = await session(request, await hubUser("sgp"));
  const remote = await session(
    request,
    await hubUser("usa1", { displayName: `${token} Remote` }),
  );
  await signIn(page, me.user);
  await openFollowing(page);

  await search(page, token);
  await expect(page.getByText("No users match")).toBeVisible();
  await chooseRegion(page, "usa1");
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/following?region=usa1&q=${token}`,
  );
  const result = row(page, `${token} Remote`);
  await expect(result).toBeVisible();
  await result.getByRole("button", { name: "Follow", exact: true }).click();
  await expect(
    result.getByRole("button", { name: "Unfollow", exact: true }),
  ).toBeVisible({ timeout: 30_000 });
  await expectFollowing(me.follows, me.token, remote.user.handle);
});

test("one character shows the hint and sends no request, and a text no user has shows No users match (PST-UI-033)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  // A fake clock lets the test move past the typing pause on purpose, so the
  // one-character text settles before the next key.
  await page.clock.install();
  await signIn(page, me.user);
  const queries: string[] = [];
  page.on("request", (sent) => {
    if (sent.url().includes("/api/hub/users/search")) {
      queries.push((sent.postDataJSON() as { query: string }).query);
    }
  });
  await openFollowing(page);

  await search(page, "x");
  await expect(page.getByText("Type at least 2 characters")).toBeVisible();
  // "x" settles: a search for it would be sent now, before "xq" is typed.
  await page.clock.runFor(1_000);
  // Real time again, for the query library's own timers.
  await page.clock.resume();

  // Two letters can match other tests' users, so wait for the answer itself.
  const answered = page.waitForResponse(
    (response) =>
      response.url().includes("/api/hub/users/search") &&
      (response.request().postDataJSON() as { query: string }).query === "xq",
  );
  await search(page, "xq");
  expect((await answered).status()).toBe(200);
  await expect(page.getByText("Type at least 2 characters")).toHaveCount(0);
  // The answer for "xq" arrived, and a request for "x" would have gone first.
  expect(queries).toEqual(["xq"]);

  await search(page, `${word()}-nobody`);
  await expect(page.getByText("No users match")).toBeVisible();
  await expect(page.getByText("Type at least 2 characters")).toHaveCount(0);

  // Clearing the box returns to the hint.
  await searchBox(page).clear();
  await expect(page.getByText("Type at least 2 characters")).toBeVisible();
  await expect(page).toHaveURL(`${HUB_PORTAL}/following?region=sgp`);
});

// ind1's coordinator link is deliberately broken in CI (config/ci/ind1.json),
// so a search of the India region really gets hub-user-search-unavailable.
test("a region that does not answer is named (PST-UI-033)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  await openFollowing(page);
  // The key presses follow the region change at once; the region must stay.
  await chooseRegion(page, "ind1");
  await search(page, "unreachable");
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/following?region=ind1&q=unreachable`,
  );
  await expect(
    page.getByText("This region did not answer. Try again later."),
  ).toBeVisible();
  await expect(page.getByText("No users match")).toHaveCount(0);
});

test("a failure other than an unreachable region names the problem (PST-UI-033)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  await page.route("**/api/hub/users/search", (route) =>
    route.fulfill({
      status: 500,
      contentType: "application/problem+json",
      body: JSON.stringify({
        type: "vetchium-problem-details/internal-server-error",
        title: "Internal server error",
        status: 500,
        detail: "Something went wrong",
      }),
    }),
  );
  await openFollowing(page);
  await search(page, "broken");
  await expect(page.getByText("No users match")).toHaveCount(0);
  await expect(page.getByRole("alert")).toContainText(
    "Something went wrong. Please try again.",
  );
  await expect(
    page.getByText("This region did not answer. Try again later."),
  ).toHaveCount(0);
});

test("a result the viewer blocked, one that blocked the viewer, and a muted one show their states (PST-UI-011 to PST-UI-013)", async ({
  page,
  request,
  hubUser,
}) => {
  const token = word();
  const me = await session(request, await hubUser("sgp"));
  const blocked = await session(
    request,
    await hubUser("sgp", { displayName: `${token} Blocked` }),
  );
  const blocker = await session(
    request,
    await hubUser("sgp", { displayName: `${token} Blocker` }),
  );
  const muted = await session(
    request,
    await hubUser("sgp", { displayName: `${token} Muted` }),
  );
  for (const [api, who] of [
    [me.blocks.block({ user: blocked.user.handle }, me.token), "block"],
    [me.blocks.mute({ user: muted.user.handle }, me.token), "mute"],
    [blocker.blocks.block({ user: me.user.handle }, blocker.token), "blocker"],
  ] as const) {
    const response = await api;
    expect(response.status(), `${who} ${await response.text()}`).toBe(204);
  }
  await expect
    .poll(
      async () =>
        (
          await expectState(
            await me.follows.state({ user: blocker.user.handle }, me.token),
          )
        ).blocked_by_them,
      { timeout: 30_000, intervals: [250] },
    )
    .toBe(true);
  await signIn(page, me.user);
  await openFollowing(page);
  await search(page, token);

  const blockedRow = row(page, `${token} Blocked`);
  await expect(
    blockedRow.getByRole("button", { name: "Follow", exact: true }),
  ).toBeDisabled();
  await expect(
    blockedRow.getByText("You blocked this user. Unblock to follow."),
  ).toBeVisible();
  await expect(
    blockedRow.getByRole("button", { name: "Unblock" }),
  ).toBeVisible();

  const blockerRow = row(page, `${token} Blocker`);
  await expect(blockerRow.getByText(blockedLine)).toBeVisible();
  await expect(
    blockerRow.getByRole("button", { name: "Follow", exact: true }),
  ).toHaveCount(0);

  const mutedRow = row(page, `${token} Muted`);
  await expect(mutedRow.getByText("Muted", { exact: true })).toBeVisible();
  await mutedRow.getByRole("button", { name: "Follow", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await expect(
    dialog.getByText(`Follow @${muted.user.handle} and unmute?`).last(),
  ).toBeVisible();
  // Cancelling follows nobody.
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  await expect(
    mutedRow.getByRole("button", { name: "Follow", exact: true }),
  ).toBeVisible();

  // Unblock from the result.
  await blockedRow.getByRole("button", { name: "Unblock" }).click();
  await expect(
    blockedRow.getByRole("button", { name: "Follow", exact: true }),
  ).toBeEnabled();
});

test("the region and the words stay in the URL, survive a reload, and fill the controls (PST-UI-033)", async ({
  page,
  request,
  hubUser,
}) => {
  const token = word();
  const me = await session(request, await hubUser("sgp"));
  await hubUser("usa1", { displayName: `${token} Remote` });
  await signIn(page, me.user);

  await page.goto(`${HUB_PORTAL}/following?region=usa1&q=${token}`);
  await expect(searchBox(page)).toHaveValue(token);
  await expect(regionPicker(page).locator("..")).toHaveAttribute(
    "title",
    "United States",
  );
  await expect(row(page, `${token} Remote`)).toBeVisible();

  await page.reload();
  await expect(searchBox(page)).toHaveValue(token);
  await expect(regionPicker(page).locator("..")).toHaveAttribute(
    "title",
    "United States",
  );
  await expect(row(page, `${token} Remote`)).toBeVisible();

  // An unknown region falls back to the session's region.
  await page.goto(`${HUB_PORTAL}/following?region=mars&q=${token}`);
  await expect(regionPicker(page).locator("..")).toHaveAttribute(
    "title",
    "Singapore",
  );
});

test("typing inside the words keeps the caret and every key, and the sidebar link starts a new search (PST-UI-033)", async ({
  page,
  request,
  hubUser,
}) => {
  const me = await session(request, await hubUser("sgp"));
  await signIn(page, me.user);
  await openFollowing(page);

  const box = searchBox(page);
  await box.click();
  await page.keyboard.type("abcd");
  await page.keyboard.press("Home");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowRight");
  // Key presses, not fill: each one renders the box before the next.
  await page.keyboard.type("ZY");
  await expect(box).toHaveValue("abZYcd");
  expect(
    await box.evaluate((input: HTMLInputElement) => input.selectionStart),
  ).toBe(4);
  await expect(page).toHaveURL(`${HUB_PORTAL}/following?region=sgp&q=abZYcd`);

  // The sidebar link opens the page afresh, with an empty box.
  await navigation(page, "Following").click();
  await expect(box).toHaveValue("");
  await expect(page.getByText("Type at least 2 characters")).toBeVisible();

  // Back returns to the search, and the page that stayed mounted reads it.
  await page.goBack();
  await expect(page).toHaveURL(`${HUB_PORTAL}/following?region=sgp&q=abZYcd`);
  await expect(box).toHaveValue("abZYcd");
});

test("Load more shows with more than 20 matches and loads the rest", async ({
  page,
  request,
  hubUser,
}) => {
  test.setTimeout(240_000);
  const token = word();
  const me = await session(request, await hubUser("sgp"));
  for (let index = 0; index < 21; index += 1) {
    await hubUser("sgp", {
      displayName: `${token} ${String(index).padStart(2, "0")}`,
    });
  }
  await signIn(page, me.user);
  await openFollowing(page);
  await search(page, token);

  const results = page.getByRole("listitem").filter({ hasText: token });
  await expect(results).toHaveCount(20);
  await page.getByRole("button", { name: "Load more" }).click();
  await expect(results).toHaveCount(21);
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
});

test("the Following page fits a 390px screen with results", async ({
  page,
  request,
  hubUser,
}) => {
  const token = word();
  const me = await session(request, await hubUser("sgp"));
  const other = await session(
    request,
    await hubUser("sgp", {
      displayName: `${token} A rather long display name for a narrow screen`,
    }),
  );
  await follow(me, other);
  await page.setViewportSize({ width: 390, height: 844 });
  await signIn(page, me.user);
  await page.goto(`${HUB_PORTAL}/following?region=sgp&q=${token}`);
  await expect(row(page, token).first()).toBeVisible();
  await expectNoHorizontalScroll(page);
  const button = await row(page, token)
    .first()
    .getByRole("button", { name: "Unfollow", exact: true })
    .boundingBox();
  expect(button).not.toBeNull();
  expect((button?.x ?? 0) + (button?.width ?? 0)).toBeLessThanOrEqual(390);
});
