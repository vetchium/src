import { createHash, randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import type { LoginRequest } from "typespec/hub/auth/login";
import type { CompleteSignupRequest } from "typespec/hub/auth/signup";
import {
  type HubAccountHomedElsewhereDetails,
  HubAccountHomedElsewhereErrorType,
} from "typespec/problem/hub/signup";
import {
  cleanupHubSignupDomain,
  cleanupHubUser,
  seedHubSignupDomain,
} from "../lib/admin-db.ts";
import { MAILPIT_ORIGIN } from "../lib/hub-api.ts";
import { stubSignupDetails } from "../lib/hub-ui-stubs.ts";
import { emailedLinkToken, HUB_PORTAL, linkPlace } from "../lib/portals.ts";
import {
  chooseOption,
  cleanupBrowserIdempotency,
  expect,
  recordRegionalAPIHosts,
  searchAndChooseOption,
  test,
} from "../lib/region-ui.ts";

// antd keeps a closed dropdown in the document, marked hidden.
const visibleDropdown = (page: Page) =>
  page.locator(".ant-select-dropdown:not(.ant-select-dropdown-hidden)");

async function chooseResidentCountry(page: Page, country: string) {
  await searchAndChooseOption(
    page,
    page.getByRole("combobox", { name: "Country you live in" }),
    country,
  );
  await expect(visibleDropdown(page)).toHaveCount(0);
}

function storage(page: Page) {
  return page.getByTestId("signup-location");
}

function storedIn(place: string) {
  return `Your data will be stored in ${place}.`;
}

function dataLocation(page: Page) {
  return page.getByRole("combobox", { name: "Location of your data" });
}

async function expectOfferedLocations(page: Page, labels: string[]) {
  await dataLocation(page).click();
  await expect(
    visibleDropdown(page).locator(".ant-select-item-option"),
  ).toHaveText(labels);
  await page.keyboard.press("Escape");
  await expect(visibleDropdown(page)).toHaveCount(0);
}

test("signup states where the chosen country's data is stored, and asks only when it has two locations", async ({
  page,
}) => {
  const hosts = recordRegionalAPIHosts(page);
  await page.goto(`${HUB_PORTAL}/signup`);
  await expect(storage(page)).toHaveCount(0);
  await expect(dataLocation(page)).toHaveCount(0);

  // Only deu holds Germany, and CI keeps its Hub signup closed.
  await chooseResidentCountry(page, "Germany");
  await expect(
    page.getByText("Signup isn't open in this country yet."),
  ).toBeVisible();
  await expect(storage(page)).toHaveCount(0);

  // Two tenants hold Canada in CI; the table lists the preferred one first.
  await chooseResidentCountry(page, "Canada");
  await expect(storage(page)).toHaveText(storedIn("US East"));
  await expectOfferedLocations(page, ["US East", "Singapore"]);
  await chooseOption(page, dataLocation(page), "Singapore");
  await expect(storage(page)).toHaveText(storedIn("Singapore"));

  // A country with one tenant states its location and asks nothing.
  await chooseResidentCountry(page, "India");
  await expect(dataLocation(page)).toHaveCount(0);
  await expect(storage(page)).toHaveText(storedIn("India"));
  expect(hosts).toEqual([]);
});

for (const path of [
  "DE",
  "DE/en-US",
  "DE/en-US/details?region=usa1",
  "DE/en-US/details?region=nowhere",
]) {
  test(`the retired signup step /signup/${path} opens the one form`, async ({
    page,
  }) => {
    const hosts = recordRegionalAPIHosts(page);
    await page.goto(`${HUB_PORTAL}/signup/${path}`);
    await expect(page).toHaveURL(`${HUB_PORTAL}/signup`);
    await expect(page.getByRole("textbox", { name: "Your name" })).toHaveValue(
      "",
    );
    await expect(storage(page)).toHaveCount(0);
    expect(hosts).toEqual([]);
  });
}

test("a signup is requested from, and completed and signed in at, the chosen region", async ({
  context,
  page,
  request,
}) => {
  const domain = `e2e-${randomUUID()}.example.test`;
  const email = `e2e+${randomUUID()}@${domain}`;
  const password = `Str0ng!${randomUUID()}`;
  const signupKeys: string[] = [];
  const completionKeys: string[] = [];
  let token: string | undefined;
  try {
    seedHubSignupDomain(domain, "sgp");
    await page.goto(`${HUB_PORTAL}/signup`);
    const hosts = recordRegionalAPIHosts(page);
    await page
      .getByRole("textbox", { name: "Your name" })
      .fill("Region Signup");
    await page.getByRole("textbox", { name: "Email", exact: true }).fill(email);
    await chooseResidentCountry(page, "Canada");
    await chooseOption(page, dataLocation(page), "Singapore");
    // Nothing typed is sent, or put in the URL, before submit.
    expect(hosts).toEqual([]);
    await expect(page).toHaveURL(`${HUB_PORTAL}/signup`);

    const sent = page.waitForRequest("**/api/hub/request-signup");
    await page.getByRole("button", { name: "Email me a link" }).click();
    const signupRequest = await sent;
    signupKeys.push(signupRequest.headers()["idempotency-key"] ?? "");
    expect(signupRequest.url()).toBe(
      "http://sgp.api.vetchium.localhost/api/hub/request-signup",
    );
    await expect(
      page.getByRole("heading", { name: "Check your email" }),
    ).toBeFocused();
    // The form stays mounted, hidden, with the same sentence.
    await expect(
      page
        .getByText(storedIn("Singapore"), { exact: true })
        .filter({ visible: true }),
    ).toBeVisible();
    expect(new Set(hosts)).toEqual(new Set(["sgp.api.vetchium.localhost"]));

    const mailbox = `${MAILPIT_ORIGIN}/view/latest.txt?query=${encodeURIComponent(
      `to:${email}`,
    )}`;
    let text = "";
    await expect
      .poll(
        async () => {
          const mail = await request.get(mailbox);
          text = mail.ok() ? await mail.text() : "";
          return emailedLinkToken(text, "/complete-signup", "sgp");
        },
        { timeout: 15_000 },
      )
      .toMatch(/^[0-9a-f]{64}$/);
    token = emailedLinkToken(text, "/complete-signup", "sgp");
    const place = linkPlace("sgp", "CA");
    expect(text).toContain(
      `${HUB_PORTAL}/complete-signup?${place}&token=${token}`,
    );

    // The emailed link alone decides the completion and sign-in region,
    // whatever the browser remembered.
    const link = await context.newPage();
    const linkHosts = recordRegionalAPIHosts(link);
    link.on("request", (sentRequest) => {
      if (sentRequest.url().endsWith("/api/hub/complete-signup")) {
        completionKeys.push(sentRequest.headers()["idempotency-key"] ?? "");
      }
    });
    await link.goto(`${HUB_PORTAL}/complete-signup?${place}&token=${token}`);
    await expect(
      link.getByText(storedIn("Singapore"), { exact: true }),
    ).toBeVisible();
    await expect(
      link.getByText(`Creating account for ${email}`, { exact: true }),
    ).toBeVisible();
    await link.getByLabel("Password", { exact: true }).fill(password);
    await link.getByLabel("Confirm password").fill(password);
    const login = link.waitForRequest("**/api/hub/login");
    await link.getByRole("button", { name: "Create account" }).click();
    expect((await login).postDataJSON() satisfies LoginRequest).toEqual({
      email_address: email,
      password,
      remember_me: false,
    });
    await expect(
      link.getByRole("heading", { name: "Welcome, Region Signup" }),
    ).toBeVisible({ timeout: 15_000 });
    await expect(link).toHaveURL(`${HUB_PORTAL}/`);
    expect(new Set(linkHosts)).toEqual(new Set(["sgp.api.vetchium.localhost"]));
  } finally {
    cleanupBrowserIdempotency("sgp", "hub:request-signup", signupKeys);
    if (token !== undefined) {
      const hash = createHash("sha256").update(token).digest("hex");
      cleanupBrowserIdempotency(
        "sgp",
        `hub:complete-signup:${hash}`,
        completionKeys,
      );
    }
    cleanupHubUser(email, "sgp");
    cleanupHubSignupDomain(domain, "sgp");
  }
});

test("a completion homed elsewhere links to sign-in", async ({ page }) => {
  const token = "b".repeat(64);
  const password = `Str0ng!${randomUUID()}`;
  await stubSignupDetails(page);
  await page.route("**/api/hub/complete-signup", async (route) => {
    expect(new URL(route.request().url()).host).toBe(
      "sgp.api.vetchium.localhost",
    );
    expect(
      route.request().postDataJSON() satisfies CompleteSignupRequest,
    ).toEqual({ signup_token: token, password });
    await route.fulfill({
      status: 409,
      contentType: "application/problem+json",
      json: {
        type: HubAccountHomedElsewhereErrorType,
        title: "Hub account stored in another location",
        status: 409,
        detail: "This email address has a Hub account in another location",
        data_country: "DE",
        location: "germany",
      } satisfies HubAccountHomedElsewhereDetails,
    });
  });

  await page.goto(
    `${HUB_PORTAL}/complete-signup?${linkPlace("sgp")}&token=${token}`,
  );
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByLabel("Confirm password").fill(password);
  await page.getByRole("button", { name: "Create account" }).click();

  const notice = page.getByTestId("complete-signup-homed-elsewhere");
  await expect(
    notice.getByText(
      "You already have a Vetchium account for Germany, stored in Germany",
    ),
  ).toBeVisible();
  await expect(
    notice.getByText(
      "This email address already belongs to that account. Sign in with it instead.",
    ),
  ).toBeVisible();
  const signIn = notice.getByRole("link", { name: "Go to sign in" });
  await expect(signIn).toHaveAttribute("href", "/login");
  await signIn.click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/login`);
  await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
});
