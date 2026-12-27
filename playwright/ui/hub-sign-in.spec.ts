import type { Page } from "@playwright/test";
import type { TestTenant } from "../lib/admin-db.ts";
import { apiOrigin, HUB_PORTAL } from "../lib/portals.ts";
import {
  chooseOption,
  cleanupBrowserIdempotency,
  expect,
  type HubTestUser,
  recordRegionalAPIHosts,
  searchAndChooseOption,
  test,
} from "../lib/region-ui.ts";

// Hub sign-in and forgot password ask for no region: the portal asks the
// default tenant, sgp in CI, which tenant the address signs in to.

const apiHost = (tenant: TestTenant) => `${tenant}.api.vetchium.localhost`;
const wrongCredentials = "The email address or password is incorrect.";
const notice = "We cannot find your account automatically right now.";

/** The selects of the form; the header has its own. */
function formSelects(page: Page) {
  return page.locator("form").getByRole("combobox");
}

function emailField(page: Page) {
  return page.getByLabel("Email address");
}

function passwordField(page: Page) {
  return page.getByLabel("Password", { exact: true });
}

async function submitSignIn(page: Page, email: string, password: string) {
  await emailField(page).fill(email);
  await passwordField(page).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

async function signIn(page: Page, user: HubTestUser) {
  await submitSignIn(page, user.email, user.password);
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
}

async function signOut(page: Page) {
  await page.getByRole("button", { name: /^Account menu for / }).click();
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/login/);
}

/** Answers every lookup as `status`, and records which tenants were asked. */
async function failLookups(page: Page, status: number): Promise<string[]> {
  const asked: string[] = [];
  await page.route("**/api/hub/find-hub-account", async (route) => {
    if (route.request().method() === "POST") {
      asked.push(new URL(route.request().url()).host);
    }
    await route.fulfill({
      status,
      headers: { "Access-Control-Allow-Origin": HUB_PORTAL },
    });
  });
  return asked;
}

for (const [tenant, residentCountry] of [
  ["sgp", "SG"],
  ["usa1", "US"],
] as const) {
  test(`a fresh browser signs in to a ${tenant} account without naming a region`, async ({
    hubUser,
    page,
  }) => {
    const user = await hubUser(tenant, { residentCountry });
    const hosts = recordRegionalAPIHosts(page);
    await page.goto(`${HUB_PORTAL}/login?region=deu`);
    await expect(formSelects(page)).toHaveCount(0);
    expect(hosts).toEqual([]);

    await signIn(page, user);
    expect(hosts[0]).toBe(apiHost("sgp"));
    expect(new Set(hosts.slice(1))).toEqual(new Set([apiHost(tenant)]));
  });
}

test("users of different tenants sign in one after the other in one browser", async ({
  hubUser,
  page,
}) => {
  const first = await hubUser("usa1", { residentCountry: "US" });
  const second = await hubUser("sgp");
  await page.goto(`${HUB_PORTAL}/login`);
  await signIn(page, first);
  await signOut(page);
  const hosts = recordRegionalAPIHosts(page);
  await signIn(page, second);
  // The tenant of the first user's session does not skip the lookup.
  expect(hosts.slice(0, 2)).toEqual([apiHost("sgp"), apiHost("sgp")]);
});

test("a mistyped address and a wrong password show the same error", async ({
  hubUser,
  page,
}) => {
  const user = await hubUser("usa1", { residentCountry: "US" });
  await page.goto(`${HUB_PORTAL}/login`);
  const alert = page.getByRole("alert");
  // The first error stays up until the next submit renders, and the button
  // ignores clicks while it loads: each attempt waits for its own answer.
  const refused = async (email: string, password: string) => {
    const answer = page.waitForResponse(
      (response) =>
        response.request().method() === "POST" &&
        response.url().endsWith("/api/hub/login"),
    );
    await submitSignIn(page, email, password);
    expect((await answer).status()).toBe(401);
    await expect(alert).toHaveText(wrongCredentials);
  };
  await refused(`mistyped-${user.email}`, user.password);
  await refused(user.email, `Wrong!${user.password}`);
  await signIn(page, user);
});

test("forgot password sends the request to the account's tenant", async ({
  hubUser,
  page,
}) => {
  const user = await hubUser("usa1", { residentCountry: "US" });
  const keys: string[] = [];
  const resets: string[] = [];
  page.on("request", async (request) => {
    if (
      request.method() === "POST" &&
      request.url().endsWith("/api/hub/request-password-reset")
    ) {
      resets.push(new URL(request.url()).host);
      const key = await request.headerValue("idempotency-key");
      if (key !== null) keys.push(key);
    }
  });
  try {
    await page.goto(`${HUB_PORTAL}/forgot-password`);
    await expect(formSelects(page)).toHaveCount(0);
    await emailField(page).fill(user.email);
    await page.getByRole("button", { name: "Email a reset link" }).click();
    await expect(
      page.getByText("If an account exists for that address", {
        exact: false,
      }),
    ).toBeVisible();
    expect(resets).toEqual([apiHost("usa1")]);
  } finally {
    cleanupBrowserIdempotency("usa1", "hub:request-password-reset", keys);
  }
});

test("while no tenant can look accounts up, the page asks for the data country and keeps what was typed", async ({
  hubUser,
  page,
}) => {
  const user = await hubUser("usa1", { residentCountry: "US" });
  const asked = await failLookups(page, 503);
  await page.goto(`${HUB_PORTAL}/login`);
  await submitSignIn(page, user.email, user.password);

  await expect(page.getByText(notice, { exact: false })).toBeVisible();
  // The default tenant, then the others in the order of the table.
  expect(asked).toEqual((["sgp", "usa1", "deu", "ind1"] as const).map(apiHost));
  await expect(emailField(page)).toHaveValue(user.email);
  await expect(passwordField(page)).toHaveValue(user.password);

  // Canada has two tenants, so the location is asked too.
  const country = page.getByRole("combobox", {
    name: "Country you selected at signup",
  });
  const location = page.getByRole("combobox", {
    name: "Location of your data",
  });
  await searchAndChooseOption(page, country, "Canada");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(
    page.getByText("Choose the location of your data."),
  ).toBeVisible();
  await chooseOption(page, location, "US East");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
});

test("forgot password asks for the data country while no tenant can look accounts up", async ({
  hubUser,
  page,
}) => {
  const user = await hubUser("usa1", { residentCountry: "US" });
  const keys: string[] = [];
  page.on("request", async (request) => {
    if (request.url().endsWith("/api/hub/request-password-reset")) {
      const key = await request.headerValue("idempotency-key");
      if (key !== null) keys.push(key);
    }
  });
  await failLookups(page, 503);
  const hosts = recordRegionalAPIHosts(page);
  try {
    await page.goto(`${HUB_PORTAL}/forgot-password`);
    await emailField(page).fill(user.email);
    await page.getByRole("button", { name: "Email a reset link" }).click();
    await expect(page.getByText(notice, { exact: false })).toBeVisible();
    await expect(emailField(page)).toHaveValue(user.email);
    await searchAndChooseOption(
      page,
      page.getByRole("combobox", { name: "Country you selected at signup" }),
      "United States",
    );
    // A country with one tenant asks for no location.
    await expect(formSelects(page)).toHaveCount(1);
    await page.getByRole("button", { name: "Email a reset link" }).click();
    await expect(
      page.getByText("If an account exists for that address", {
        exact: false,
      }),
    ).toBeVisible();
    expect(hosts.at(-1)).toBe(apiHost("usa1"));
  } finally {
    cleanupBrowserIdempotency("usa1", "hub:request-password-reset", keys);
  }
});

test("sign-in still works while the default tenant alone cannot look accounts up", async ({
  hubUser,
  page,
}) => {
  const user = await hubUser("usa1", { residentCountry: "US" });
  await page.route(`${apiOrigin("sgp")}/api/hub/find-hub-account`, (route) =>
    route.fulfill({
      status: 503,
      headers: { "Access-Control-Allow-Origin": HUB_PORTAL },
    }),
  );
  const hosts = recordRegionalAPIHosts(page);
  await page.goto(`${HUB_PORTAL}/login`);
  await signIn(page, user);
  expect(hosts.slice(0, 3)).toEqual(
    (["sgp", "usa1", "usa1"] as const).map(apiHost),
  );
});

test("a rate-limited lookup is shown, and no other tenant is asked", async ({
  page,
}) => {
  const asked = await failLookups(page, 429);
  await page.goto(`${HUB_PORTAL}/login`);
  await submitSignIn(page, "person@example.com", "a password");
  await expect(page.getByRole("alert")).toHaveText(
    "Too many attempts. Please wait and try again.",
  );
  expect(asked).toEqual([apiHost("sgp")]);
  await expect(formSelects(page)).toHaveCount(0);
});
