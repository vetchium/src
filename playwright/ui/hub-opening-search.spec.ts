import { randomUUID } from "node:crypto";
import type { Locator, Page } from "@playwright/test";
import type { OpeningContent } from "typespec/common/openings";
import type { SearchOpeningsRequest } from "typespec/hub/openings/search";
import type { OrgOpening } from "typespec/orgs/openings/types";
import { IdealJobMissingError } from "typespec/problem/hub/openings";
import { loginOrg, OrgsAPI } from "../lib/orgs-api.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import {
  chooseOption,
  expect,
  type OrgTestOrg,
  searchAndChooseOption,
  test,
} from "../lib/region-ui.ts";

async function signIn(page: Page, user: { email: string; password: string }) {
  await page.goto(`${HUB_PORTAL}/login`);
  await page.getByLabel("Email address").fill(user.email);
  await page.getByLabel("Password", { exact: true }).fill(user.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(
    page.getByRole("heading", { name: /^(Welcome|Hello), / }),
  ).toBeVisible();
}

/** A word no other test puts in a title, so a search sees only this test's
 * Openings among everything the shared stack holds. */
function token(): string {
  return `t${randomUUID().replaceAll("-", "").slice(0, 12)}`;
}

function content(
  title: string,
  overrides: Partial<OpeningContent> = {},
): OpeningContent {
  return {
    title,
    description: "Build reliable services.",
    language: "en",
    employing_country: "SG",
    work_arrangement: "on_site",
    employment_type: "full_time",
    positions: 1,
    ...overrides,
  };
}

async function publish(
  api: OrgsAPI,
  org: OrgTestOrg,
  openings: OpeningContent[],
): Promise<OrgOpening[]> {
  const token = await loginOrg(api, org);
  const published: OrgOpening[] = [];
  for (const opening of openings) {
    const created = await api.createOpening(token, {
      content: opening,
      hiring_manager_email: org.emailAddress,
      recruiter_email: org.emailAddress,
      team_member_emails: [],
    });
    expect(created.status(), await created.text()).toBe(201);
    const draft = (await created.json()) as OrgOpening;
    const response = await api.requestOpeningChange(token, {
      opening_number: draft.opening_number,
      version: draft.version,
      kind: "publish",
    });
    expect(response.status(), await response.text()).toBe(200);
    published.push((await response.json()) as OrgOpening);
  }
  return published;
}

/** Records the body of every search the page sends. */
function recordSearches(page: Page): SearchOpeningsRequest[] {
  const bodies: SearchOpeningsRequest[] = [];
  page.on("request", (request) => {
    if (request.url().endsWith("/api/hub/search-openings"))
      bodies.push(request.postDataJSON() as SearchOpeningsRequest);
  });
  return bodies;
}

function opening(page: Page, title: string) {
  return page.getByRole("link", {
    name: `${title} (opens in a new tab)`,
    exact: true,
  });
}

/** Clicks `target` and returns the new tab it opens. */
async function newTab(page: Page, target: Locator): Promise<Page> {
  const popup = page.waitForEvent("popup");
  await target.click();
  return popup;
}

test.describe.configure({ timeout: 90_000 });

test("the Openings navigation entry opens the search, which asks for no region", async ({
  hubUser,
  page,
}) => {
  await signIn(page, await hubUser("sgp"));
  await page.getByRole("menuitem", { name: "Openings" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings`);
  await expect(
    page.getByRole("heading", { name: "Openings", level: 1 }),
  ).toBeVisible();
  await expect(page).toHaveTitle("Openings | Vetchium");
  await expect(page.locator('meta[name="robots"]')).toHaveAttribute(
    "content",
    "noindex",
  );
  await expect(page.getByRole("combobox", { name: "Region" })).toHaveCount(0);
});

test("keyword, tag, country, arrangement, and salary filters narrow results and survive reload and back", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const local = await org("sgp");
  const word = token();
  await publish(new OrgsAPI(request, "sgp"), local, [
    content(`${word} Go developer`, {
      tags: ["golang"],
      salary: { currency: "SGD", min: 5000, max: 8000, period: "month" },
    }),
    content(`${word} Remote writer`, {
      employing_country: "US",
      work_arrangement: "remote",
      remote_eligibility: { kind: "worldwide" },
      employment_type: "part_time",
    }),
    content(`${word} Hybrid analyst`, {
      employing_country: "US",
      work_arrangement: "hybrid",
      employment_type: "contract",
    }),
  ]);
  const go = `${word} Go developer`;
  const writer = `${word} Remote writer`;
  const analyst = `${word} Hybrid analyst`;
  await signIn(page, await hubUser("sgp"));

  await page.goto(`${HUB_PORTAL}/openings`);
  await page.getByRole("searchbox", { name: "Keyword" }).fill(word);
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings?q=${word}`);
  for (const title of [go, writer, analyst])
    await expect(opening(page, title)).toBeVisible();
  await expect(page.getByText("SGD 5,000–8,000 per month")).toHaveCount(1);

  // A keyword of one character is refused beside the box and never sent.
  await page.getByRole("searchbox", { name: "Keyword" }).fill("x");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page.getByText("Enter 2 to 200 characters.")).toBeVisible();
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings?q=${word}`);

  await page.getByRole("button", { name: "More filters" }).click();
  await searchAndChooseOption(
    page,
    page.getByRole("combobox", { name: "Tags" }),
    "Go",
  );
  await expect(page).toHaveURL(/[?&]tag=golang/);
  await expect(opening(page, go)).toBeVisible();
  await expect(opening(page, writer)).toHaveCount(0);
  await page.reload();
  await expect(opening(page, go)).toBeVisible();
  await expect(opening(page, analyst)).toHaveCount(0);
  await expect(page.getByTitle("Go", { exact: true })).toBeVisible();

  // Where the user may work matches on-site Openings employed there and
  // remote Openings open worldwide.
  await page.goto(`${HUB_PORTAL}/openings?q=${word}`);
  await page.getByRole("button", { name: "More filters" }).click();
  await searchAndChooseOption(
    page,
    page.getByRole("combobox", { name: "Where you may work" }),
    "Singapore",
  );
  await page.keyboard.press("Escape");
  await expect(page).toHaveURL(/[?&]country=SG/);
  await expect(opening(page, go)).toBeVisible();
  await expect(opening(page, writer)).toBeVisible();
  await expect(opening(page, analyst)).toHaveCount(0);
  await chooseOption(
    page,
    page.getByRole("combobox", { name: "Work arrangement" }),
    "Remote",
  );
  await page.keyboard.press("Escape");
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/openings?q=${word}&country=SG&arrangement=remote`,
  );
  await expect(opening(page, writer)).toBeVisible();
  await expect(opening(page, go)).toHaveCount(0);
  await page.reload();
  await expect(opening(page, writer)).toBeVisible();
  await expect(opening(page, go)).toHaveCount(0);
  await page.getByRole("link", { name: "Playwright Org" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/org/${local.domain}`);
  await page.goBack();
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/openings?q=${word}&country=SG&arrangement=remote`,
  );
  await expect(opening(page, writer)).toBeVisible();
  await expect(opening(page, go)).toHaveCount(0);

  await page.goto(`${HUB_PORTAL}/openings?q=${word}`);
  await page.getByRole("button", { name: "More filters" }).click();
  await page
    .getByRole("switch", { name: "Only openings that show a salary" })
    .click();
  await expect(page).toHaveURL(/[?&]salary=1/);
  await expect(opening(page, go)).toBeVisible();
  await expect(opening(page, writer)).toHaveCount(0);
  await expect(opening(page, analyst)).toHaveCount(0);
  await page.reload();
  await expect(opening(page, go)).toBeVisible();
  await expect(
    page.getByRole("switch", { name: "Only openings that show a salary" }),
  ).toBeChecked();
});

test("hand-edited values the API would refuse are dropped, not sent", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const local = await org("sgp");
  const word = token();
  await publish(new OrgsAPI(request, "sgp"), local, [
    content(`${word} Plain role`),
  ]);
  await signIn(page, await hubUser("sgp"));
  const searches = recordSearches(page);
  await page.goto(
    `${HUB_PORTAL}/openings?q=${word}&tag=Not_A_Tag&country=XX&arrangement=office&posted=3&experience=abc&education=phd&salary=yes&region=gone`,
  );
  await expect(opening(page, `${word} Plain role`)).toBeVisible();
  expect(searches).toEqual([{ keyword: word }]);
});

test("the search finds the Openings of every country, and the Org typeahead suggests and filters", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const word = token();
  const sgp = new OrgsAPI(request, "sgp");
  const first = await org("sgp");
  const second = await org("sgp");
  const remote = await org("usa1");
  await publish(sgp, first, [content(`${word} Alpha`)]);
  await publish(sgp, second, [content(`${word} Beta`)]);
  const [remoteOpening] = await publish(new OrgsAPI(request, "usa1"), remote, [
    content(`${word} Remote`, {
      employing_country: "US",
      work_arrangement: "remote",
      remote_eligibility: { kind: "worldwide" },
    }),
  ]);
  await signIn(page, await hubUser("sgp"));
  await page.goto(`${HUB_PORTAL}/openings?q=${word}`);
  await expect(opening(page, `${word} Alpha`)).toBeVisible();
  await expect(opening(page, `${word} Beta`)).toBeVisible();
  await expect(opening(page, `${word} Remote`)).toBeVisible();

  await page.getByRole("button", { name: "More filters" }).click();
  await page.getByRole("combobox", { name: "Organization" }).fill(first.domain);
  await page
    .locator(".ant-select-dropdown:visible")
    .getByTitle(`Playwright Org (${first.domain})`, { exact: true })
    .click();
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/openings?q=${word}&org=${first.domain}`,
  );
  await expect(opening(page, `${word} Alpha`)).toBeVisible();
  await expect(opening(page, `${word} Beta`)).toHaveCount(0);

  // An Org of another country is suggested too.
  await page.goto(`${HUB_PORTAL}/openings?q=${word}`);
  await page.getByRole("button", { name: "More filters" }).click();
  await page
    .getByRole("combobox", { name: "Organization" })
    .fill(remote.domain);
  await page
    .locator(".ant-select-dropdown:visible")
    .getByTitle(`Playwright Org (${remote.domain})`, { exact: true })
    .click();
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/openings?q=${word}&org=${remote.domain}`,
  );
  await expect(opening(page, `${word} Remote`)).toBeVisible();
  await expect(opening(page, `${word} Alpha`)).toHaveCount(0);

  // The card links to the Org page, and to the Opening page in a new tab.
  await page.getByRole("link", { name: "Playwright Org" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/org/${remote.domain}`);
  await page.goBack();
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/openings?q=${word}&org=${remote.domain}`,
  );
  const link = opening(page, `${word} Remote`);
  for (const target of [link.getByRole("heading"), link.locator("svg")]) {
    const opened = await newTab(page, target);
    await expect(opened).toHaveURL(
      `${HUB_PORTAL}/org/${remote.domain}/openings/${remoteOpening?.opening_number}`,
    );
    // The test signed in without "Remember me": the new tab stays signed in
    // only because the link copies session storage into it.
    await expect(
      opened.getByRole("heading", { name: `${word} Remote` }),
    ).toBeVisible();
    await opened.close();
    await expect(page).toHaveURL(
      `${HUB_PORTAL}/openings?q=${word}&org=${remote.domain}`,
    );
  }
});

test("results page forward and back, and a filter change restarts at the first page", async ({
  hubUser,
  page,
}) => {
  await signIn(page, await hubUser("sgp"));
  const bodies: SearchOpeningsRequest[] = [];
  await page.route("**/api/hub/search-openings", (route) => {
    const body = route.request().postDataJSON() as SearchOpeningsRequest;
    bodies.push(body);
    const secondPage = body.pagination_key === "next-page";
    return route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        openings: [
          {
            org: {
              domain: "pages.example.com",
              display_name: "Page Org",
              country: "SG",
            },
            opening: {
              opening_number: secondPage ? 2 : 1,
              title: secondPage ? "Second opening" : "First opening",
              employing_country: "SG",
              work_arrangement: "hybrid",
              employment_type: "full_time",
              first_published_at: "2026-01-01T00:00:00Z",
              tags: [],
            },
          },
        ],
        ...(secondPage ? {} : { next_pagination_key: "next-page" }),
        unavailable_locations: [],
      }),
    });
  });
  await page.goto(`${HUB_PORTAL}/openings`);
  await expect(opening(page, "First opening")).toBeVisible();
  await page.getByRole("button", { name: "Next" }).click();
  await expect(opening(page, "Second opening")).toBeVisible();
  await page.getByRole("button", { name: "Previous" }).click();
  await expect(opening(page, "First opening")).toBeVisible();
  await page.getByRole("button", { name: "Next" }).click();
  await expect(opening(page, "Second opening")).toBeVisible();
  await page.getByRole("searchbox", { name: "Keyword" }).fill("engineer");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(opening(page, "First opening")).toBeVisible();
  // Pages already read come from the cache, so only new reads are sent.
  expect(bodies).toEqual([
    {},
    { pagination_key: "next-page" },
    { keyword: "engineer" },
  ]);
});

test("a search without results offers to clear filters", async ({
  hubUser,
  page,
}) => {
  await signIn(page, await hubUser("sgp"));
  await page.goto(`${HUB_PORTAL}/openings?q=${token()}`);
  await expect(page.getByText("No openings match this search.")).toBeVisible();
  await page.getByRole("button", { name: "Clear filters" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings`);
  await expect(page.getByRole("searchbox", { name: "Keyword" })).toHaveValue(
    "",
  );
});

test("locations that did not answer are named, and Try again asks them", async ({
  hubUser,
  page,
}) => {
  await signIn(page, await hubUser("sgp"));
  const bodies: SearchOpeningsRequest[] = [];
  await page.route("**/api/hub/search-openings", (route) => {
    const body = route.request().postDataJSON() as SearchOpeningsRequest;
    bodies.push(body);
    return route.fulfill({
      json: {
        openings: [],
        unavailable_locations: body.retry_unavailable
          ? []
          : ["us-east", "germany"],
      },
    });
  });
  await page.goto(`${HUB_PORTAL}/openings`);
  const notice = page.getByRole("alert");
  await expect(notice).toContainText("No answer from US East and Germany");
  await expect(notice).toContainText(
    "Some openings are not shown. Openings in other countries can be missing too.",
  );
  // The button goes with the warning, so the focus moves to the results.
  await notice.getByRole("button", { name: "Try again" }).press("Enter");
  await expect(notice).toHaveCount(0);
  await expect(
    page.getByRole("heading", { name: "Results", level: 2 }),
  ).toBeFocused();
  expect(bodies).toEqual([{}, { retry_unavailable: true }]);
});

test("the Org typeahead names the locations that did not answer", async ({
  hubUser,
  page,
}) => {
  await signIn(page, await hubUser("sgp"));
  await page.route("**/api/hub/suggest-opening-orgs", (route) =>
    route.fulfill({
      json: { orgs: [], unavailable_locations: ["germany"] },
    }),
  );
  await page.goto(`${HUB_PORTAL}/openings`);
  await page.getByRole("button", { name: "More filters" }).click();
  await page.getByRole("combobox", { name: "Organization" }).fill("acme");
  await expect(
    page
      .getByRole("status")
      .filter({ hasText: "Some organizations may not be suggested." }),
  ).toHaveText(
    "No answer from Germany. Some organizations may not be suggested.",
  );
});

test("a failed Try again keeps the results, the warning, and the paging", async ({
  hubUser,
  page,
}) => {
  await signIn(page, await hubUser("sgp"));
  let reads = 0;
  await page.route("**/api/hub/search-openings", (route) => {
    reads += 1;
    if (reads === 2) return route.fulfill({ status: 500 });
    return route.fulfill({
      json: {
        openings: [
          {
            org: {
              domain: "kept.example.com",
              display_name: "Kept Org",
              country: "SG",
            },
            opening: {
              opening_number: 1,
              title: "Kept opening",
              employing_country: "SG",
              work_arrangement: "hybrid",
              employment_type: "full_time",
              first_published_at: "2026-01-01T00:00:00Z",
              tags: [],
            },
          },
        ],
        next_pagination_key: "next-page",
        unavailable_locations: reads === 1 ? ["germany"] : [],
      },
    });
  });
  await page.goto(`${HUB_PORTAL}/openings`);
  const warning = page
    .getByRole("alert")
    .filter({ hasText: "No answer from Germany" });
  const retry = warning.getByRole("button", { name: "Try again" });
  await retry.press("Enter");

  await expect(
    page.getByRole("alert").filter({ hasText: "Something went wrong" }),
  ).toBeVisible();
  await expect(opening(page, "Kept opening")).toBeVisible();
  await expect(warning).toBeVisible();
  await expect(page.getByRole("button", { name: "Next" })).toBeVisible();
  // The button is still there, so the focus stays on it.
  await expect(retry).toBeFocused();
  await expect(page.getByRole("button", { name: "Try again" })).toHaveCount(1);

  await retry.press("Enter");
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(opening(page, "Kept opening")).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Results", level: 2 }),
  ).toBeFocused();
});

test("the error's Try again keeps the focus in the page when a location is missing", async ({
  hubUser,
  page,
}) => {
  await signIn(page, await hubUser("sgp"));
  let failNext = false;
  let missing: string[] = [];
  await page.route("**/api/hub/search-openings", (route) => {
    if (failNext) {
      failNext = false;
      return route.fulfill({ status: 500 });
    }
    return route.fulfill({
      json: {
        openings: [],
        next_pagination_key: "next-page",
        unavailable_locations: missing,
      },
    });
  });
  await page.clock.install();
  await page.goto(`${HUB_PORTAL}/openings`);
  await page.getByRole("button", { name: "Next" }).click();
  await expect(page.getByRole("button", { name: "Previous" })).toBeVisible();

  // The first page is stale by now, so going back reads it again, in vain.
  await page.clock.fastForward("01:00");
  failNext = true;
  await page.getByRole("button", { name: "Previous" }).click();
  const retry = page.getByRole("button", { name: "Try again" });
  await expect(retry).toBeVisible();
  missing = ["germany"];
  await retry.press("Enter");

  await expect(page.getByRole("alert")).toContainText("No answer from Germany");
  await expect(
    page.getByRole("heading", { name: "Results", level: 2 }),
  ).toBeFocused();
});

test("result cards show tags in the portal language", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const local = await org("sgp");
  const word = token();
  await publish(new OrgsAPI(request, "sgp"), local, [
    content(`${word} People partner`, { tags: ["human-resources", "golang"] }),
  ]);
  await signIn(page, await hubUser("sgp"));
  await page.goto(`${HUB_PORTAL}/openings?q=${word}`);
  await expect(
    page.getByRole("list", { name: "Tags" }).getByRole("listitem"),
  ).toHaveText(["Human Resources", "Go"]);
  await page.getByRole("combobox", { name: "Select language" }).click();
  await page.getByRole("option", { name: "Deutsch (Deutschland)" }).click();
  await expect(
    page.getByRole("heading", { name: "Stellen", level: 1 }),
  ).toBeVisible();
  await expect(
    page.getByRole("list", { name: "Schlagwörter" }).getByRole("listitem"),
  ).toHaveText(["Personalwesen", "Go"]);
});

test("the Home search box opens Opening search with its keyword, or unfiltered when empty", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const local = await org("sgp");
  const word = token();
  await publish(new OrgsAPI(request, "sgp"), local, [
    content(`${word} Home role`),
  ]);
  await signIn(page, await hubUser("sgp"));
  const box = page.getByRole("searchbox", { name: "Search openings" });
  await box.fill(` ${word} `);
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings?q=${word}`);
  await expect(opening(page, `${word} Home role`)).toBeVisible();
  await expect(page.getByRole("searchbox", { name: "Keyword" })).toHaveValue(
    word,
  );

  await page.getByRole("menuitem", { name: "Home" }).click();
  await box.fill("x");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page.getByText("Enter 2 to 200 characters.")).toBeVisible();
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
  await box.fill("");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings`);
  await expect(page.getByRole("searchbox", { name: "Keyword" })).toHaveValue(
    "",
  );
});

const matchOption = "Best match for my ideal job";

/** Saves the ideal job through Home's setup. */
async function saveIdealJob(page: Page, text: string) {
  await page.goto(`${HUB_PORTAL}/`);
  await page.getByRole("textbox", { name: "My ideal job" }).fill(text);
  await page.getByRole("button", { name: "Save and continue" }).click();
  await expect(
    page.getByRole("heading", { name: "Where have you worked?" }),
  ).toBeFocused();
}

async function expectSort(page: Page, label: string) {
  await expect(
    page.getByRole("combobox", { name: "Sort by" }).locator(".."),
  ).toHaveAttribute("title", label);
}

function titles(page: Page, word: string) {
  return page.getByRole("link", { name: new RegExp(`^${word} `) });
}

test("without an ideal job the match sort is disabled, links to Preferences, and a sort=match URL is dropped", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const local = await org("sgp");
  const word = token();
  await publish(new OrgsAPI(request, "sgp"), local, [
    content(`${word} Plain role`),
  ]);
  await signIn(page, await hubUser("sgp"));
  const searches = recordSearches(page);
  await page.goto(`${HUB_PORTAL}/openings?q=${word}&sort=match`);
  await expect(opening(page, `${word} Plain role`)).toBeVisible();
  expect(searches).toEqual([{ keyword: word }]);

  const sort = page.getByRole("combobox", { name: "Sort by" });
  await expectSort(page, "Newest");
  await sort.click();
  const option = page
    .locator(".ant-select-dropdown:visible")
    .getByTitle(matchOption, { exact: true });
  await expect(option).toHaveAttribute("aria-disabled", "true");
  await option.click({ force: true });
  await page.keyboard.press("Escape");
  await expectSort(page, "Newest");
  expect(searches).toEqual([{ keyword: word }]);
  await expect(
    page.getByText("To sort by match, save your ideal job."),
  ).toBeVisible();
  await page.getByRole("link", { name: "Add your ideal job" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/settings/preferences`);
});

test("the match sort ranks every country's Openings by the ideal job and survives reload and back", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const word = token();
  const skill = token();
  const titled = `${word} ${skill} lead`;
  const described = `${word} Support role`;
  const local = await org("sgp");
  const remote = await org("usa1");
  // The description match is published last, so newest lists it first.
  await publish(new OrgsAPI(request, "sgp"), local, [
    content(titled),
    content(described, { description: `Work with ${skill} daily.` }),
  ]);
  await publish(new OrgsAPI(request, "usa1"), remote, [
    content(`${word} Remote ${skill}`, { employing_country: "US" }),
    content(`${word} Remote other`, { employing_country: "US" }),
  ]);
  await signIn(page, await hubUser("sgp"));
  await saveIdealJob(page, `${skill} engineering`);

  await page.goto(`${HUB_PORTAL}/openings?q=${word}`);
  const newest = [
    `${word} Remote other`,
    `${word} Remote ${skill}`,
    described,
    titled,
  ];
  // Equal title matches are ordered newest first, in whichever country.
  const matching = [`${word} Remote ${skill}`, titled, described];
  await expect(titles(page, word)).toHaveText(newest);
  await chooseOption(
    page,
    page.getByRole("combobox", { name: "Sort by" }),
    matchOption,
  );
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings?q=${word}&sort=match`);
  await expect(titles(page, word)).toHaveText(matching);
  await expect(
    page.getByText("To sort by match, save your ideal job."),
  ).toHaveCount(0);

  await page.reload();
  await expect(titles(page, word)).toHaveText(matching);
  await expectSort(page, matchOption);
  await page.getByRole("link", { name: "Playwright Org" }).first().click();
  await expect(page).toHaveURL(/\/org\//);
  await page.goBack();
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings?q=${word}&sort=match`);
  await expect(titles(page, word)).toHaveText(matching);

  await chooseOption(
    page,
    page.getByRole("combobox", { name: "Sort by" }),
    "Newest",
  );
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings?q=${word}`);
  await expect(titles(page, word)).toHaveText(newest);
});

test("a new ideal job saved in Preferences reranks a match search the page already showed", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const word = token();
  const first = token();
  const second = token();
  await publish(new OrgsAPI(request, "sgp"), await org("sgp"), [
    content(`${word} ${first} lead`),
    content(`${word} ${second} lead`),
  ]);
  await signIn(page, await hubUser("sgp"));
  await saveIdealJob(page, `${first} engineering`);
  await page.goto(`${HUB_PORTAL}/openings?q=${word}&sort=match`);
  await expect(titles(page, word)).toHaveText([`${word} ${first} lead`]);

  // In-app navigation keeps the cached search, which must not outlive the
  // ideal job it was ranked by.
  await page.getByRole("menuitem", { name: "Preferences" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/settings/preferences`);
  await page
    .getByRole("textbox", { name: "My ideal job" })
    .fill(`${second} engineering`);
  await page.getByRole("button", { name: "Save ideal job" }).click();
  await expect(
    page.getByRole("button", { name: "Save ideal job" }),
  ).toHaveCount(0);
  await page.goBack();
  await expect(page).toHaveURL(`${HUB_PORTAL}/openings?q=${word}&sort=match`);
  await expect(titles(page, word)).toHaveText([`${word} ${second} lead`]);
});

for (const answered of [false, true]) {
  const when = answered ? "after" : "before";
  test(`Enter picks the Organization typed in full ${when} the search answers`, async ({
    hubUser,
    page,
  }) => {
    const orgs = [
      { display_name: "Acme Alpha", domain: "acme-alpha.test", country: "SG" },
      { display_name: "Acme", domain: "acme-zeta.test", country: "SG" },
    ];
    await page.route("**/api/hub/suggest-opening-orgs", async (route) => {
      const { query } = route.request().postDataJSON() as { query: string };
      if (query === "ac" || answered) await route.fulfill({ json: { orgs } });
    });
    await signIn(page, await hubUser("sgp"));
    await page.goto(`${HUB_PORTAL}/openings`);
    await page.getByRole("button", { name: "More filters" }).click();
    const picker = page.getByRole("combobox", { name: "Organization" });
    await picker.fill("ac");
    const options = page.locator(
      ".ant-select-dropdown:visible .ant-select-item-option-content",
    );
    await expect(options).toHaveCount(2);
    const searched = answered
      ? page.waitForRequest(
          (sent) =>
            sent.url().endsWith("/suggest-opening-orgs") &&
            sent.postDataJSON().query === "Acme",
        )
      : undefined;
    await picker.fill("Acme");
    if (searched) {
      await (await searched).response();
      await expect(options).toHaveCount(2);
    }
    await picker.press("Enter");
    await expect
      .poll(() => new URL(page.url()).searchParams.get("org"))
      .toBe("acme-zeta.test");
  });
}

test("a hub-ideal-job-missing answer links to Preferences", async ({
  hubUser,
  page,
}) => {
  await signIn(page, await hubUser("sgp"));
  await saveIdealJob(page, "Platform engineer");
  // The ideal job is removed elsewhere after this page read my-info.
  await page.route("**/api/hub/search-openings", (route) =>
    route.fulfill({
      status: 422,
      contentType: "application/problem+json",
      body: JSON.stringify(IdealJobMissingError),
    }),
  );
  await page.goto(`${HUB_PORTAL}/openings?sort=match`);
  await expect(
    page.getByText(
      "Your ideal job is not saved, so openings cannot be sorted by match.",
    ),
  ).toBeVisible();
  await page
    .getByRole("alert")
    .getByRole("link", { name: "Add your ideal job" })
    .click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/settings/preferences`);
});

test("j and k move the focus through the results, and the keyword box keeps its letters (OPN-SRCH-020)", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const word = token();
  await publish(new OrgsAPI(request, "sgp"), await org("sgp"), [
    content(`${word} First`),
    content(`${word} Second`),
    content(`${word} Third`),
  ]);
  await signIn(page, await hubUser("sgp"));
  await page.getByRole("menuitem", { name: "Openings" }).click();
  const keyword = page.getByRole("searchbox", { name: "Keyword" });
  await keyword.fill(word);
  await page.getByRole("button", { name: "Search", exact: true }).click();
  const items = page.getByRole("article");
  await expect(items).toHaveCount(3);

  // A search leaves the focus in the keyword box, which keeps its letters.
  await expect(keyword).toBeFocused();
  await page.getByRole("heading", { name: "Results" }).click();
  await page.keyboard.press("j");
  await expect(items.nth(0)).toBeFocused();
  await page.keyboard.press("j");
  await expect(items.nth(1)).toBeFocused();
  await expect(items.nth(1)).toBeInViewport({ ratio: 1 });
  await page.keyboard.press("k");
  await expect(items.nth(0)).toBeFocused();

  // Tab goes on to the links of the focused result.
  await page.keyboard.press("Tab");
  await expect(
    items.nth(0).getByRole("link", { name: "Playwright Org" }),
  ).toBeFocused();

  await keyword.fill("");
  await keyword.pressSequentially("jk");
  await expect(keyword).toHaveValue("jk");
  await expect(keyword).toBeFocused();
});
