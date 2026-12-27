import type { Page } from "@playwright/test";
import type { TestTenant } from "../lib/admin-db.ts";
import type { SignedUpOrg } from "../lib/orgs-api.ts";
import { accountMenu, signOut } from "../lib/orgs-ui.ts";
import { apiOrigin, ORGS_PORTAL } from "../lib/portals.ts";
import {
  chooseOption,
  cleanupBrowserIdempotency,
  expect,
  recordRegionalAPIHosts,
  searchAndChooseOption,
  test,
} from "../lib/region-ui.ts";

// Orgs sign-in and forgot password ask for no region: the portal asks the
// default tenant, sgp in CI, which tenant the domain signs in to.

const apiHost = (tenant: TestTenant) => `${tenant}.api.vetchium.localhost`;
const wrongCredentials =
  "The organization domain, email address, or password is incorrect.";
const unknownDomain = "No organization uses this domain.";
const notice = "We cannot find your organization automatically right now.";

/** The selects of the form; the header has its own. */
function formSelects(page: Page) {
  return page.locator("form").getByRole("combobox");
}

function domainField(page: Page) {
  return page.getByLabel("Organization domain");
}

function emailField(page: Page) {
  return page.getByLabel("Email address");
}

function passwordField(page: Page) {
  return page.getByLabel("Password", { exact: true });
}

async function submitSignIn(
  page: Page,
  domain: string,
  email: string,
  password: string,
) {
  await domainField(page).fill(domain);
  await emailField(page).fill(email);
  await passwordField(page).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

async function signIn(page: Page, org: SignedUpOrg) {
  await submitSignIn(page, org.domain, org.emailAddress, org.password);
  await expect(accountMenu(page)).toHaveAccessibleName(
    `Account menu for ${org.emailAddress}`,
  );
}

/** Answers every lookup as `status`, and records which tenants were asked. */
async function failLookups(page: Page, status: number): Promise<string[]> {
  const asked: string[] = [];
  await page.route("**/api/orgs/find-org", async (route) => {
    if (route.request().method() === "POST") {
      asked.push(new URL(route.request().url()).host);
    }
    await route.fulfill({
      status,
      headers: { "Access-Control-Allow-Origin": ORGS_PORTAL },
    });
  });
  return asked;
}

for (const tenant of ["sgp", "usa1"] as const) {
  test(`a fresh browser signs in to a ${tenant} Org by its domain alone`, async ({
    org,
    page,
  }) => {
    const signedUp = await org(tenant);
    const hosts = recordRegionalAPIHosts(page);
    await page.goto(`${ORGS_PORTAL}/login?region=deu`);
    await expect(formSelects(page)).toHaveCount(0);
    expect(hosts).toEqual([]);

    await signIn(page, signedUp);
    expect(hosts[0]).toBe(apiHost("sgp"));
    expect(new Set(hosts.slice(1))).toEqual(new Set([apiHost(tenant)]));
  });
}

test("Orgs of different tenants sign in one after the other in one browser", async ({
  org,
  page,
}) => {
  const first = await org("usa1");
  const second = await org("sgp");
  await page.goto(`${ORGS_PORTAL}/login`);
  await signIn(page, first);
  await signOut(page);
  await expect(page).toHaveURL(/\/login/);
  const hosts = recordRegionalAPIHosts(page);
  await signIn(page, second);
  // The tenant of the first Org's session does not skip the lookup.
  expect(hosts.slice(0, 2)).toEqual([apiHost("sgp"), apiHost("sgp")]);
});

test("an unknown domain is named, and a wrong password is not explained", async ({
  org,
  page,
}) => {
  const signedUp = await org("usa1");
  await page.goto(`${ORGS_PORTAL}/login`);
  const alert = page.getByRole("alert");
  const hosts = recordRegionalAPIHosts(page);
  await submitSignIn(
    page,
    `unknown-${signedUp.domain}`,
    signedUp.emailAddress,
    signedUp.password,
  );
  await expect(alert).toHaveText(unknownDomain);
  // The password goes nowhere for a domain that no Org uses.
  expect(hosts).toEqual([apiHost("sgp")]);

  await submitSignIn(
    page,
    signedUp.domain,
    signedUp.emailAddress,
    `Wrong!${signedUp.password}`,
  );
  await expect(alert).toHaveText(wrongCredentials);
  await signIn(page, signedUp);
});

test("forgot password sends the request to the Org's tenant", async ({
  org,
  page,
}) => {
  const signedUp = await org("usa1");
  const keys: string[] = [];
  const resets: string[] = [];
  page.on("request", async (request) => {
    if (
      request.method() === "POST" &&
      request.url().endsWith("/api/orgs/request-password-reset")
    ) {
      resets.push(new URL(request.url()).host);
      const key = await request.headerValue("idempotency-key");
      if (key !== null) keys.push(key);
    }
  });
  try {
    await page.goto(`${ORGS_PORTAL}/forgot-password`);
    await expect(formSelects(page)).toHaveCount(0);
    await domainField(page).fill(signedUp.domain);
    await emailField(page).fill(signedUp.emailAddress);
    await page.getByRole("button", { name: "Send reset link" }).click();
    await expect(page.getByTestId("forgot-password-sent")).toBeVisible();
    expect(resets).toEqual([apiHost("usa1")]);
  } finally {
    cleanupBrowserIdempotency("usa1", "orgs:request-password-reset", keys);
  }
});

test("while no tenant can look domains up, the page asks for the data country and keeps what was typed", async ({
  org,
  page,
}) => {
  const signedUp = await org("usa1");
  const asked = await failLookups(page, 503);
  await page.goto(`${ORGS_PORTAL}/login`);
  await submitSignIn(
    page,
    signedUp.domain,
    signedUp.emailAddress,
    signedUp.password,
  );

  await expect(page.getByText(notice, { exact: false })).toBeVisible();
  // The default tenant, then the others in the order of the table.
  expect(asked).toEqual((["sgp", "usa1", "deu", "ind1"] as const).map(apiHost));
  await expect(domainField(page)).toHaveValue(signedUp.domain);
  await expect(passwordField(page)).toHaveValue(signedUp.password);

  // Canada has two tenants, so the location is asked too.
  const country = page.getByRole("combobox", {
    name: "Country selected at signup",
  });
  const location = page.getByRole("combobox", {
    name: "Location of the data",
  });
  await searchAndChooseOption(page, country, "Canada");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(
    page.getByText("Choose the location of the data."),
  ).toBeVisible();
  await chooseOption(page, location, "US East");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(accountMenu(page)).toBeVisible();
});

test("forgot password asks for the data country while no tenant can look domains up", async ({
  org,
  page,
}) => {
  const signedUp = await org("usa1");
  const keys: string[] = [];
  const resets: string[] = [];
  page.on("request", async (request) => {
    if (
      request.method() === "POST" &&
      request.url().endsWith("/api/orgs/request-password-reset")
    ) {
      resets.push(new URL(request.url()).host);
      const key = await request.headerValue("idempotency-key");
      if (key !== null) keys.push(key);
    }
  });
  await failLookups(page, 503);
  try {
    await page.goto(`${ORGS_PORTAL}/forgot-password`);
    await domainField(page).fill(signedUp.domain);
    await emailField(page).fill(signedUp.emailAddress);
    await page.getByRole("button", { name: "Send reset link" }).click();
    await expect(page.getByText(notice, { exact: false })).toBeVisible();
    await expect(domainField(page)).toHaveValue(signedUp.domain);
    await expect(emailField(page)).toHaveValue(signedUp.emailAddress);
    expect(resets).toEqual([]);

    await searchAndChooseOption(
      page,
      page.getByRole("combobox", { name: "Country selected at signup" }),
      "United States",
    );
    // A country with one tenant asks for no location.
    await expect(formSelects(page)).toHaveCount(1);
    await page.getByRole("button", { name: "Send reset link" }).click();
    await expect(page.getByTestId("forgot-password-sent")).toBeVisible();
    expect(resets).toEqual([apiHost("usa1")]);
  } finally {
    cleanupBrowserIdempotency("usa1", "orgs:request-password-reset", keys);
  }
});

test("sign-in still works while the default tenant alone cannot look domains up", async ({
  org,
  page,
}) => {
  const signedUp = await org("usa1");
  await page.route(`${apiOrigin("sgp")}/api/orgs/find-org`, (route) =>
    route.fulfill({
      status: 503,
      headers: { "Access-Control-Allow-Origin": ORGS_PORTAL },
    }),
  );
  const hosts = recordRegionalAPIHosts(page);
  await page.goto(`${ORGS_PORTAL}/login`);
  await signIn(page, signedUp);
  expect(hosts.slice(0, 3)).toEqual(
    (["sgp", "usa1", "usa1"] as const).map(apiHost),
  );
});

test("a rate-limited lookup is shown, and no other tenant is asked", async ({
  page,
}) => {
  const asked = await failLookups(page, 429);
  await page.goto(`${ORGS_PORTAL}/login`);
  await submitSignIn(page, "example.com", "person@example.com", "a password");
  await expect(page.getByRole("alert")).toHaveText(
    "Too many attempts. Wait a moment and try again.",
  );
  expect(asked).toEqual([apiHost("sgp")]);
  await expect(formSelects(page)).toHaveCount(0);
});
