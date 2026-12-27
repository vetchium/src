import { expect, type Locator, test } from "@playwright/test";
import { stubShellReads } from "../lib/hub-ui-stubs.ts";
import { expectContinuousNavigationEdge } from "../lib/navigation-edge.ts";
import { HUB_PORTAL, rememberRegion } from "../lib/portals.ts";
import { searchAndChooseOption } from "../lib/region-ui.ts";

const sessionKey = "vetchium.hub.session";
const sessionToken = "s".repeat(64);
const handle = "perso000-00000000001";

function myInfo(sessionAuthenticatedAt = new Date().toISOString()) {
  return {
    handle,
    email_address: "person@example.com",
    display_name: "Example Person",
    preferred_language: "en-US",
    resident_country: "SG",
    preferred_job_countries: ["SG"],
    totp_enabled: false,
    recovery_codes_remaining: 0,
    session_authenticated_at: sessionAuthenticatedAt,
    looking_for_job: false,
    // A returning user who hid the setup on Home.
    job_search_prompt_dismissed: true,
  };
}

async function provideMyInfo(
  page: import("@playwright/test").Page,
  sessionAuthenticatedAt?: string,
) {
  await page.route("**/api/hub/my-info", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(myInfo(sessionAuthenticatedAt)),
    });
  });
}

function mySubscription() {
  return {
    plan_oid: "hub-free-tier",
    cancel_at_period_end: false,
  };
}

async function provideMySubscription(page: import("@playwright/test").Page) {
  await page.route("**/api/hub/my-subscription", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(mySubscription()),
    });
  });
}

/** A stubbed sign-in has no account for the real lookup to find. */
async function provideHomeTenant(page: import("@playwright/test").Page) {
  await page.route("**/api/hub/find-hub-account", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ tenant_id: "sgp" }),
    });
  });
}

/** The home page summarizes the signed-in user's own profile. */
async function provideOwnProfile(page: import("@playwright/test").Page) {
  await page.route("**/api/hub/profile/read", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        display_name: "Example Person",
        handle,
        resident_country: "SG",
        websites: [],
        work_experiences: [],
        educational_qualifications: [],
        certifications: [],
        language_abilities: [],
      }),
    });
  });
}

async function provideStoredSession(
  page: import("@playwright/test").Page,
  extra: Record<string, unknown> = {},
) {
  await stubShellReads(page);
  await provideOwnProfile(page);
  await page.addInitScript(
    ({ key, sessionToken, handle, extra }) =>
      sessionStorage.setItem(
        key,
        JSON.stringify({
          tenantId: "sgp",
          session: {
            session_token: sessionToken,
            session_expires_at: new Date(Date.now() + 60_000).toISOString(),
            preferred_language: "en-US",
            resident_country: "SG",
            handle,
            remembered: false,
            ...extra,
          },
        }),
      ),
    { key: sessionKey, sessionToken, handle, extra },
  );
}

test("a visitor without a session enters through sign in", async ({ page }) => {
  await page.goto(HUB_PORTAL);

  await expect(page).toHaveURL(`${HUB_PORTAL}/login`);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await expect(
    page.getByRole("textbox", { name: "Email address" }),
  ).toBeEnabled();
  await expect(page.getByLabel("Password", { exact: true })).toBeEnabled();
  await expect(
    page.getByRole("link", { name: "Create an account" }),
  ).toBeVisible();
  await expect(page.locator("body")).not.toContainText("Hub");
});

test("a suggested primary color recolors the portal and survives a reload", async ({
  page,
}) => {
  await page.goto(HUB_PORTAL);
  const picker = page.getByRole("button", { name: "Primary color" });
  const icon = picker.getByRole("img");
  await expect(icon).toHaveCSS("color", "rgb(37, 99, 235)");

  await picker.click();
  const suggested = page.getByRole("group", { name: "Suggested colors" });
  await suggested.getByRole("button", { name: "#722ed1" }).click();
  await expect(icon).toHaveCSS("color", "rgb(114, 46, 209)");
  await expect(
    suggested.getByRole("button", { name: "#722ed1" }),
  ).toHaveAttribute("aria-pressed", "true");

  await page.reload();
  await expect(icon).toHaveCSS("color", "rgb(114, 46, 209)");

  await picker.click();
  await page
    .getByRole("group", { name: "Suggested colors" })
    .getByRole("button", { name: "#2563eb" })
    .click();
  await expect(icon).toHaveCSS("color", "rgb(37, 99, 235)");
  expect(
    await page.evaluate(() => localStorage.getItem("vetchium.primaryColor")),
  ).toBeNull();
});

test("a custom primary color applies unless white text on it is unreadable", async ({
  page,
}) => {
  await page.goto(HUB_PORTAL);
  const picker = page.getByRole("button", { name: "Primary color" });
  const icon = picker.getByRole("img");
  await picker.click();
  const hex = page.getByRole("tooltip").getByRole("textbox");

  await hex.fill("0b6e4f");
  await expect(icon).toHaveCSS("color", "rgb(11, 110, 79)");

  await hex.fill("ffe58f");
  await expect(
    page.getByText("Too light for white text on buttons."),
  ).toBeVisible();
  await expect(icon).toHaveCSS("color", "rgb(11, 110, 79)");

  await page.reload();
  await expect(icon).toHaveCSS("color", "rgb(11, 110, 79)");
});

test("a stored primary color that is not usable falls back to the portal's own", async ({
  page,
}) => {
  await page.addInitScript(() =>
    localStorage.setItem("vetchium.primaryColor", "#ffe58f"),
  );
  await page.goto(HUB_PORTAL);

  await expect(
    page.getByRole("button", { name: "Primary color" }).getByRole("img"),
  ).toHaveCSS("color", "rgb(37, 99, 235)");
});

/** The color painted just inside an element's bottom edge, below what it
 * holds. */
async function backgroundAtBottom(element: Locator) {
  return element.evaluate((node) => {
    const box = node.getBoundingClientRect();
    let painted = document.elementFromPoint(
      box.x + box.width / 2,
      Math.min(box.bottom, innerHeight) - 8,
    );
    while (painted !== null) {
      const color = getComputedStyle(painted).backgroundColor;
      if (color !== "rgba(0, 0, 0, 0)") return color;
      painted = painted.parentElement;
    }
    return "transparent";
  });
}

test("the navigation's background matches its menu in light and dark mode", async ({
  page,
}) => {
  await provideStoredSession(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(HUB_PORTAL);
  const sidebar = page.getByRole("complementary");
  const drawer = page.getByRole("dialog", { name: "Navigation" });
  const expectMenuColor = async (container: Locator) => {
    const menu = container.getByRole("menu").first();
    await expect(menu).toBeVisible();
    await expect
      .poll(async () => {
        const below = await backgroundAtBottom(container);
        const color = await menu.evaluate(
          (node) => getComputedStyle(node).backgroundColor,
        );
        return below === color ? "the menu's color" : `${below} under ${color}`;
      })
      .toBe("the menu's color");
  };

  await expectMenuColor(sidebar);
  const toggle = page.getByRole("switch", {
    name: "Switch light or dark mode",
  });
  await toggle.click();
  await expect(toggle).toBeChecked();
  await expectMenuColor(sidebar);

  await page.setViewportSize({ width: 390, height: 900 });
  await page.getByRole("button", { name: "Open navigation" }).click();
  await expectMenuColor(drawer);
});

test("the sidebar folds to icons and unfolds again", async ({ page }) => {
  await provideStoredSession(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(HUB_PORTAL);
  const sidebar = page.getByRole("complementary");
  const toggle = page.getByRole("button", { name: "Navigation" });
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await expect(sidebar.getByText("Timeline")).toBeVisible();

  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  await expect(sidebar.getByText("Timeline")).toBeHidden();
  await expect(sidebar.getByRole("menuitem")).not.toHaveCount(0);

  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await expect(sidebar.getByText("Timeline")).toBeVisible();
});

test("the sidebar's border runs its full height", async ({ page }) => {
  await provideStoredSession(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  await page.goto(HUB_PORTAL);
  await expectContinuousNavigationEdge(page);
});

test("a visitor with a stored session lands on a personal home page", async ({
  page,
}) => {
  await provideStoredSession(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  await page.goto(`${HUB_PORTAL}/login`);

  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
  await expect(
    page.getByRole("heading", { name: "Hello, Example Person" }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "View as others see it" }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "See plans" })).toBeVisible();
  await expect(page.getByRole("menuitem")).toHaveCount(12);
  await expect(page.getByRole("menuitem", { name: "Home" })).toBeVisible();
  await expect(page.locator("body")).not.toContainText("Hub");
});

test("a session stored by an older portal keeps working and drops the retired DID", async ({
  page,
}) => {
  await provideStoredSession(page, {
    hub_user_did: "018f7e32-7b5a-7d31-8fd0-f7e2a852f144",
  });
  await provideMyInfo(page);
  await provideMySubscription(page);
  await page.route("**/api/hub/set-preferred-language", async (route) => {
    await route.fulfill({ status: 204 });
  });
  await page.goto(HUB_PORTAL);
  await expect(
    page.getByRole("heading", { name: "Hello, Example Person" }),
  ).toBeVisible();

  await page.getByRole("combobox", { name: "Select language" }).click();
  await page.getByRole("option", { name: "Deutsch (Deutschland)" }).click();
  await expect
    .poll(async () => {
      const value = await page.evaluate(
        (key) => sessionStorage.getItem(key),
        sessionKey,
      );
      return value === null ? undefined : JSON.parse(value).session;
    })
    .toEqual(expect.objectContaining({ preferred_language: "de-DE" }));
  const stored = await page.evaluate(
    (key) => sessionStorage.getItem(key),
    sessionKey,
  );
  expect(JSON.parse(stored ?? "{}").session).not.toHaveProperty("hub_user_did");
});

test("an authenticated language change reaches the server and updates the session", async ({
  page,
}) => {
  await provideStoredSession(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  await page.route("**/api/hub/set-preferred-language", async (route) => {
    await route.fulfill({ status: 204 });
  });
  await page.goto(HUB_PORTAL);

  const languageRequest = page.waitForRequest(
    "**/api/hub/set-preferred-language",
  );
  await page.getByRole("combobox", { name: "Select language" }).click();
  await page.getByRole("option", { name: "Deutsch (Deutschland)" }).click();

  const request = await languageRequest;
  expect(request.method()).toBe("POST");
  expect(request.postDataJSON()).toEqual({ preferred_language: "de-DE" });
  await expect(
    page.getByRole("heading", { name: "Hallo, Example Person" }),
  ).toBeVisible();
  await expect
    .poll(async () => {
      const value = await page.evaluate(
        (key) => sessionStorage.getItem(key),
        sessionKey,
      );
      return value === null
        ? undefined
        : (
            JSON.parse(value) as {
              session?: { preferred_language?: unknown };
            }
          ).session?.preferred_language;
    })
    .toBe("de-DE");
});

test("a rejected authenticated language change keeps the current language", async ({
  page,
}) => {
  await provideStoredSession(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  await page.route("**/api/hub/set-preferred-language", async (route) => {
    await route.fulfill({
      status: 500,
      contentType: "application/problem+json",
      body: JSON.stringify({
        type: "about:blank",
        title: "Internal Server Error",
        status: 500,
      }),
    });
  });
  await page.goto(HUB_PORTAL);

  await page.getByRole("combobox", { name: "Select language" }).click();
  await page.getByRole("option", { name: "Deutsch (Deutschland)" }).click();

  await expect(
    page.getByText("The language could not be changed. Please try again."),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Hello, Example Person" }),
  ).toBeVisible();
  const storedSession = await page.evaluate(
    (key) => sessionStorage.getItem(key),
    sessionKey,
  );
  expect(storedSession).not.toBeNull();
  expect(
    (
      JSON.parse(storedSession ?? "{}") as {
        session?: { preferred_language?: unknown };
      }
    ).session?.preferred_language,
  ).toBe("en-US");
});

test("sign out clears the stored session and returns to sign in", async ({
  page,
}) => {
  await provideStoredSession(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  await page.route("**/api/hub/logout", async (route) => {
    await route.fulfill({ status: 204 });
  });
  await page.goto(HUB_PORTAL);
  const accountMenu = page.getByRole("button", {
    name: "Account menu for Example Person",
  });
  await expect(accountMenu).toContainText("Example Person");
  await expect(accountMenu).toContainText("E");
  await expect(accountMenu.locator("img")).toHaveCount(0);
  await accountMenu.click();
  await page.getByRole("menuitem", { name: "Sign out" }).click();

  await expect(page).toHaveURL(`${HUB_PORTAL}/login`);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(
    await page.evaluate((key) => sessionStorage.getItem(key), sessionKey),
  ).toBeNull();
});

test("the account menu shows the profile picture", async ({ page }) => {
  await provideStoredSession(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  const picture =
    "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=";
  await page.route("**/api/hub/profile/read", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        display_name: "Example Person",
        handle,
        resident_country: "SG",
        profile_picture_url: picture,
        websites: [],
        work_experiences: [],
        educational_qualifications: [],
        certifications: [],
        language_abilities: [],
      }),
    });
  });
  await page.goto(HUB_PORTAL);

  const accountMenu = page.getByRole("button", {
    name: "Account menu for Example Person",
  });
  await expect(accountMenu.locator("img")).toHaveAttribute("src", picture);
});

test("the single home entry remains usable on a narrow viewport", async ({
  page,
}) => {
  await provideStoredSession(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  await page.setViewportSize({ width: 320, height: 720 });
  await page.goto(HUB_PORTAL);

  const header = page.getByRole("banner");
  await expect(
    header.getByRole("button", { name: "Open navigation" }),
  ).toBeVisible();
  await expect(
    header.getByRole("button", { name: "Vetchium home" }),
  ).toBeVisible();
  expect(
    await header.evaluate(
      (element) => element.scrollWidth <= element.clientWidth,
    ),
  ).toBe(true);

  await header.getByRole("button", { name: "Open navigation" }).click();
  const navigation = page.getByRole("dialog", { name: "Navigation" });
  await expect(navigation.getByRole("menuitem")).toHaveCount(12);
  for (const name of [
    "Home",
    "Timeline",
    "Following",
    "Openings",
    "My profile",
    "Applications",
    "Messages",
    "Plan",
    "Account & security",
    "Preferences",
    "Professional emails",
  ]) {
    await expect(navigation.getByRole("menuitem", { name })).toBeVisible();
  }
  await expect(navigation.getByText("Settings", { exact: true })).toBeVisible();
  await navigation.getByRole("menuitem", { name: "Preferences" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/settings/preferences`);
  await expect(
    page.getByRole("heading", { name: "Preferences", level: 1 }),
  ).toBeVisible();
});

test("signup offers ISO resident countries", async ({ page }) => {
  await page.goto(`${HUB_PORTAL}/signup`);
  await expect(
    page.getByRole("heading", { name: "Create your account" }),
  ).toBeVisible();
  await expect(page.locator("body")).not.toContainText("Hub");
  const residentCountry = page.getByRole("combobox", {
    name: "Country you live in",
  });
  await residentCountry.fill("Singapore");
  await expect(
    page.locator(".ant-select-item-option-content", {
      hasText: /^Singapore$/,
    }),
  ).toBeVisible();
  await residentCountry.fill("United States");
  await expect(
    page.locator(".ant-select-item-option-content", {
      hasText: /^United States$/,
    }),
  ).toBeVisible();
});

test("signup localizes CLDR country names", async ({ page }) => {
  await page.addInitScript(() =>
    localStorage.setItem("vetchium.language", "de-DE"),
  );
  await page.goto(`${HUB_PORTAL}/signup`);
  const residentCountry = page.getByRole("combobox", { name: "Wohnsitzland" });
  await residentCountry.fill("Singapur");
  await expect(
    page.locator(".ant-select-item-option-content", {
      hasText: /^Singapur$/,
    }),
  ).toBeVisible();
});

test("password sign in stores the returned session and opens the home page", async ({
  context,
  page,
}) => {
  await rememberRegion(context, "hub", "sgp");
  await stubShellReads(page);
  await provideOwnProfile(page);
  await provideMyInfo(page);
  await provideMySubscription(page);
  await provideHomeTenant(page);
  await page.route("**/api/hub/login", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        authentication_state: "authenticated",
        session_token: sessionToken,
        session_expires_at: new Date(Date.now() + 86_400_000).toISOString(),
        preferred_language: "en-US",
        resident_country: "SG",
        handle,
      }),
    });
  });
  await page.goto(`${HUB_PORTAL}/login`);
  await page
    .getByRole("textbox", { name: "Email address" })
    .fill("person@example.com");
  await page.getByLabel("Password", { exact: true }).fill("a valid password");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
  await expect(
    page.getByRole("heading", { name: "Hello, Example Person" }),
  ).toBeVisible();
  expect(
    await page.evaluate((key) => sessionStorage.getItem(key), sessionKey),
  ).toContain(sessionToken);
});

test("an API authentication failure clears the matching session", async ({
  page,
}) => {
  await provideStoredSession(page);
  await page.route("**/api/hub/my-info", async (route) => {
    await route.fulfill({
      status: 401,
      contentType: "application/problem+json",
      body: JSON.stringify({
        type: "vetchium-problem-details/hub-authentication-required",
        title: "Hub authentication required",
        status: 401,
      }),
    });
  });
  await page.goto(`${HUB_PORTAL}/settings/profile`);
  await expect(page).toHaveURL(/\/login\?returnTo=/);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(
    await page.evaluate((key) => sessionStorage.getItem(key), sessionKey),
  ).toBeNull();
});

test("an old session asks for password confirmation before security settings", async ({
  page,
}) => {
  await provideStoredSession(page);
  await provideMyInfo(page, new Date(Date.now() - 10 * 60_000).toISOString());
  await provideMySubscription(page);
  await page.goto(`${HUB_PORTAL}/settings/security`);
  await expect(page).toHaveURL(/\/reauthenticate\?returnTo=/);
  await expect(
    page.getByRole("heading", { name: "Confirm your password" }),
  ).toBeVisible();
});

test("recovery-code sign in uses text input and can restart", async ({
  context,
  page,
}) => {
  await rememberRegion(context, "hub", "sgp");
  await provideHomeTenant(page);
  await page.route("**/api/hub/login", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        authentication_state: "totp_required",
        login_challenge_token: "c".repeat(64),
        login_challenge_expires_at: new Date(Date.now() + 60_000).toISOString(),
      }),
    });
  });
  await page.goto(`${HUB_PORTAL}/login`);
  await page
    .getByRole("textbox", { name: "Email address" })
    .fill("person@example.com");
  await page.getByLabel("Password", { exact: true }).fill("a valid password");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(/\/login\/two-factor/);
  await page.getByText("Recovery code", { exact: true }).click();
  const code = page.getByRole("textbox", { name: "Recovery code" });
  await expect(code).toHaveAttribute("inputmode", "text");
  await page.getByRole("button", { name: "Start sign in again" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/login`);
});

test("unknown routes show a useful not-found page", async ({ page }) => {
  await page.goto(`${HUB_PORTAL}/does-not-exist`);
  await expect(page.getByText("Page not found", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Go to home" })).toBeVisible();
});

test("signup sends the current interface language", async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem("vetchium.language", "ta");
    Object.defineProperty(navigator, "languages", {
      configurable: true,
      get: () => ["de-AT"],
    });
  });
  await page.route("**/api/hub/request-signup", (route) =>
    route.fulfill({ status: 202 }),
  );
  await page.goto(`${HUB_PORTAL}/signup`);
  await page
    .getByRole("textbox", { name: "உங்கள் பெயர்", exact: true })
    .fill("Example Person");
  await page
    .getByRole("textbox", { name: "மின்னஞ்சல்", exact: true })
    .fill("person@example.com");
  const country = page.getByRole("combobox", { name: "வசிக்கும் நாடு" });
  await searchAndChooseOption(page, country, "சிங்கப்பூர்");
  const sent = page.waitForRequest("**/api/hub/request-signup");
  await page.getByRole("button", { name: "இணைப்பை மின்னஞ்சலில் அனுப்பு" }).click();
  expect((await sent).postDataJSON().preferred_language).toBe("ta");
});

test("a first visit matches the browser's BCP 47 locale", async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "languages", {
      configurable: true,
      get: () => ["de-AT", "en-US"],
    });
  });
  await page.goto(`${HUB_PORTAL}/signup`);
  await expect(
    page.getByRole("heading", { name: "Konto erstellen" }),
  ).toBeVisible();
  await expect(
    page.getByRole("banner").getByText("Deutsch (Deutschland)", {
      exact: true,
    }),
  ).toBeVisible();
});

test("job countries update independently of residence", async ({ page }) => {
  await provideStoredSession(page);
  await provideMySubscription(page);
  let countries = ["SG"];
  await page.route("**/api/hub/my-info", async (route) => {
    await route.fulfill({
      json: { ...myInfo(), preferred_job_countries: countries },
    });
  });
  await page.route("**/api/hub/set-preferred-job-countries", async (route) => {
    expect(route.request().postDataJSON()).toEqual({
      preferred_job_countries: ["SG", "FR"],
    });
    countries = ["SG", "FR"];
    await route.fulfill({ status: 204 });
  });
  await page.goto(`${HUB_PORTAL}/settings/preferences`);
  const jobs = page.getByRole("combobox", { name: "Preferred job countries" });
  await jobs.fill("France");
  await jobs.press("Enter");
  await expect.poll(() => countries).toEqual(["SG", "FR"]);
  await page.keyboard.press("Escape");
  await expect(page.getByText("France", { exact: true })).toBeVisible();
  await expect(
    page.getByText("Choose up to 10 countries.", { exact: false }),
  ).toBeVisible();
});
