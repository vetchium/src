import type { Page, Request, Route } from "@playwright/test";
import type { RequestSignupRequest } from "typespec/hub/auth/signup";
import { RateLimitExceededError } from "typespec/problem/common";
import {
  SignupDomainNotAllowedError,
  SignupUnavailableError,
} from "typespec/problem/hub/signup";
import { HUB_PORTAL } from "../lib/portals.ts";
import {
  chooseOption,
  expect,
  recordRegionalAPIHosts,
  searchAndChooseOption,
  test,
} from "../lib/region-ui.ts";

const german = {
  name: "Geben Sie Ihren Namen mit höchstens 200 Zeichen ein.",
  email: "Geben Sie eine gültige E-Mail-Adresse ein.",
  country: "Wählen Sie Ihr Wohnsitzland.",
  refused:
    "Mit dieser E-Mail-Domain ist keine Registrierung möglich. Versuchen Sie eine andere Adresse.",
};

const accepted = (route: Route) => route.fulfill({ status: 202 });

function refused(problem: { status: number }) {
  return (route: Route) =>
    route.fulfill({
      status: problem.status,
      contentType: "application/problem+json",
      json: problem,
    });
}

/** Answers request-signup with each of `answers` in turn, then accepts. */
async function stubSignup(
  page: Page,
  ...answers: ((route: Route) => Promise<void>)[]
): Promise<Request[]> {
  const requests: Request[] = [];
  await page.route("**/api/hub/request-signup", async (route) => {
    const answer = answers[requests.length] ?? accepted;
    requests.push(route.request());
    await answer(route);
  });
  return requests;
}

const body = (request: Request | undefined) =>
  request?.postDataJSON() as RequestSignupRequest;
const key = (request: Request | undefined) =>
  request?.headers()["idempotency-key"];

const name = (page: Page) => page.getByRole("textbox", { name: "Your name" });
const email = (page: Page) =>
  page.getByRole("textbox", { name: "Email", exact: true });
const country = (page: Page) =>
  page.getByRole("combobox", { name: "Country you live in" });
const location = (page: Page) =>
  page.getByRole("combobox", { name: "Location of your data" });
const storage = (page: Page) => page.getByTestId("signup-location");
const storedIn = (place: string) => `Your data will be stored in ${place}.`;
// The form stays mounted, hidden, behind the page that says a link was sent.
const sentStorage = (page: Page, place: string) =>
  page.getByText(storedIn(place), { exact: true }).filter({ visible: true });
const send = (page: Page) =>
  page.getByRole("button", { name: "Email me a link" }).click();

async function fillForm(
  page: Page,
  address = "person@example.com",
  residence = "Singapore",
) {
  await page.goto(`${HUB_PORTAL}/signup`);
  await name(page).fill(" Example Person ");
  await email(page).fill(address);
  await searchAndChooseOption(page, country(page), residence);
}

test("signup explains every missing or invalid field and sends nothing", async ({
  page,
}) => {
  const hosts = recordRegionalAPIHosts(page);
  await page.goto(`${HUB_PORTAL}/signup`);
  await send(page);
  await expect(
    page.getByText("Enter your name, up to 200 characters."),
  ).toBeVisible();
  await expect(page.getByText("Enter a valid email address.")).toBeVisible();
  await expect(page.getByText("Choose the country you live in.")).toBeVisible();
  await expect(name(page)).toBeFocused();

  await name(page).fill("x".repeat(201));
  await email(page).fill("not-an-address");
  await send(page);
  await expect(
    page.getByText("Enter your name, up to 200 characters."),
  ).toBeVisible();
  await expect(page.getByText("Enter a valid email address.")).toBeVisible();
  expect(hosts).toEqual([]);
});

test("field errors follow the language, and a valid field gains none", async ({
  page,
}) => {
  const hosts = recordRegionalAPIHosts(page);
  await page.goto(`${HUB_PORTAL}/signup`);
  await name(page).fill("Example Person");
  await email(page).fill("not-an-address");
  await send(page);
  await expect(page.getByText("Enter a valid email address.")).toBeVisible();

  await chooseOption(
    page,
    page.getByRole("combobox", { name: "Select language" }),
    "Deutsch (Deutschland)",
  );
  await expect(page.getByText(german.email)).toBeVisible();
  await expect(page.getByText(german.country)).toBeVisible();
  await expect(page.getByText(german.name)).toHaveCount(0);
  await expect(
    page.getByRole("textbox", { name: "Ihr Name", exact: true }),
  ).toHaveValue("Example Person");
  await expect(
    page.getByRole("combobox", { name: "Sprache auswählen" }),
  ).toBeFocused();
  expect(hosts).toEqual([]);
});

test("a server's refusal of a field follows the language and sends nothing again", async ({
  page,
}) => {
  const requests = await stubSignup(page, refused(SignupDomainNotAllowedError));
  await fillForm(page);
  await send(page);
  await expect(
    page.getByText(
      "Signup isn't open to this email domain. Try another address.",
    ),
  ).toBeVisible();

  await chooseOption(
    page,
    page.getByRole("combobox", { name: "Select language" }),
    "Deutsch (Deutschland)",
  );
  await expect(page.getByText(german.refused)).toBeVisible();
  await expect(
    page.getByRole("combobox", { name: "Sprache auswählen" }),
  ).toBeFocused();
  expect(requests).toHaveLength(1);
});

test("each signup field explains itself to the keyboard and the pointer", async ({
  page,
}) => {
  await page.goto(`${HUB_PORTAL}/signup`);
  await name(page).focus();
  await page.keyboard.press("Tab");
  await expect(
    page.getByRole("button", { name: "About Email", exact: true }),
  ).toBeFocused();
  await expect(page.getByRole("tooltip")).toHaveText(
    "For sign-in and notifications. Never shown on your profile.",
  );
  await page.keyboard.press("Tab");
  await expect(email(page)).toBeFocused();
  await expect(page.getByRole("tooltip")).toHaveCount(0);

  await page
    .getByRole("button", { name: "About Country you live in", exact: true })
    .click();
  await expect(page.getByRole("tooltip")).toHaveText(
    "Shown on your profile. You can still apply to jobs worldwide.",
  );
  await page.keyboard.press("Escape");
  // What the country decides is stated before one is chosen.
  await expect(
    page.getByText(
      "Choose the country where you live. It decides where we store your account and profile.",
    ),
  ).toBeVisible();
  await expect(storage(page)).toHaveCount(0);
  await searchAndChooseOption(page, country(page), "Singapore");
  // One tenant holds Singapore: the location is stated, not asked.
  await expect(storage(page)).toHaveText(storedIn("Singapore"));
  await expect(location(page)).toHaveCount(0);
});

test("a changed country moves the second request to its tenant", async ({
  page,
}) => {
  const requests = await stubSignup(page);
  await fillForm(page);
  await send(page);
  await expect(
    page.getByRole("heading", { name: "Check your email" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Use a different email" }).click();
  await searchAndChooseOption(page, country(page), "India");
  await expect(storage(page)).toHaveText(storedIn("India"));
  await send(page);
  await expect(
    page.getByRole("heading", { name: "Check your email" }),
  ).toBeVisible();
  await expect(sentStorage(page, "India")).toBeVisible();

  expect(requests.map((request) => new URL(request.url()).host)).toEqual([
    "sgp.api.vetchium.localhost",
    "ind1.api.vetchium.localhost",
  ]);
  expect(body(requests[0]).data_country).toBe("SG");
  expect(body(requests[1]).data_country).toBe("IN");
  expect(key(requests[1])).not.toBe(key(requests[0]));
});

test("the header's language when sent is the email's language, with no second language field", async ({
  page,
}) => {
  const requests = await stubSignup(page);
  await fillForm(page);
  // The country is the form's only choice.
  await expect(page.getByRole("main").getByRole("combobox")).toHaveCount(1);
  await page.getByRole("combobox", { name: "Select language" }).click();
  await page.getByRole("option", { name: "Deutsch (Deutschland)" }).click();
  await expect(
    page.getByRole("textbox", { name: "Ihr Name", exact: true }),
  ).toHaveValue(" Example Person ");
  await page.getByRole("button", { name: "Link per E-Mail senden" }).click();
  await expect(
    page.getByRole("heading", { name: "E-Mails prüfen" }),
  ).toBeVisible();
  expect(body(requests[0])).toEqual({
    display_name: "Example Person",
    email_address: "person@example.com",
    preferred_language: "de-DE",
    data_country: "SG",
  });
});

test("a sent link offers no second send, only the filled form again", async ({
  page,
}) => {
  const requests = await stubSignup(
    page,
    accepted,
    refused(RateLimitExceededError),
  );
  await fillForm(page, "typo@example.com");
  await send(page);
  await expect(
    page.getByText(
      "If typo@example.com can be used, a link to finish signup is on its way.",
    ),
  ).toBeVisible();
  await expect(email(page)).toHaveCount(0);

  await expect(
    page.getByText(
      "The email can take a few minutes. If it does not arrive, check your spam folder.",
    ),
  ).toBeVisible();
  await expect(page.getByRole("main").getByRole("button")).toHaveText([
    "Use a different email",
  ]);

  await page.getByRole("button", { name: "Use a different email" }).click();
  await expect(email(page)).toBeFocused();
  await expect(email(page)).toHaveValue("typo@example.com");
  await expect(name(page)).toHaveValue(" Example Person ");
  await expect(storage(page)).toHaveText(storedIn("Singapore"));
  await email(page).fill("right@example.com");
  await send(page);
  await expect(page.getByRole("alert")).toContainText(
    "Too many attempts. Please wait and try again.",
  );
  await send(page);
  await expect(page.getByText("right@example.com")).toBeVisible();
  expect(requests).toHaveLength(3);
  expect(body(requests[2]).email_address).toBe("right@example.com");
  // A new send has a new key; retrying a failed one keeps its key.
  expect(key(requests[1])).not.toBe(key(requests[0]));
  expect(key(requests[2])).toBe(key(requests[1]));
});

test("a refused email domain is the email field's error", async ({ page }) => {
  const requests = await stubSignup(page, refused(SignupDomainNotAllowedError));
  await fillForm(page, "person@unlisted.example");
  await send(page);
  const error = page.getByText(
    "Signup isn't open to this email domain. Try another address.",
  );
  await expect(error).toHaveCount(1);
  await expect(error).toBeVisible();
  await expect(email(page)).toBeFocused();
  await email(page).fill("person@example.com");
  await expect(error).toHaveCount(0);
  await send(page);
  await expect(
    page.getByRole("heading", { name: "Check your email" }),
  ).toBeVisible();
  expect(key(requests[1])).not.toBe(key(requests[0]));
});

test("after a location refuses signup, another can be chosen", async ({
  page,
}) => {
  const requests = await stubSignup(page, refused(SignupUnavailableError));
  // Two tenants hold Canada in CI, so there is another one to choose.
  await fillForm(page, "person@example.com", "Canada");
  await send(page);
  await expect(page.getByRole("alert")).toContainText(
    "This location is not accepting signup for your country. Try again later.",
  );
  await chooseOption(page, location(page), "Singapore");
  await send(page);
  await expect(
    page.getByRole("heading", { name: "Check your email" }),
  ).toBeVisible();
  await expect(sentStorage(page, "Singapore")).toBeVisible();
  expect(new URL(requests[1]?.url() ?? "").host).toBe(
    "sgp.api.vetchium.localhost",
  );
  expect(key(requests[1])).not.toBe(key(requests[0]));
});

test("a server failure keeps what was typed", async ({ page }) => {
  await stubSignup(page, (route) => route.fulfill({ status: 500 }));
  await fillForm(page);
  await send(page);
  await expect(page.getByRole("alert")).toContainText(
    "Something went wrong. Please try again.",
  );
  await expect(name(page)).toHaveValue(" Example Person ");
  await expect(email(page)).toHaveValue("person@example.com");
});

test("a tap opens a field's explanation", async ({ browser }) => {
  const context = await browser.newContext({
    hasTouch: true,
    isMobile: true,
    reducedMotion: "reduce",
    viewport: { width: 390, height: 844 },
  });
  try {
    const page = await context.newPage();
    await page.goto(`${HUB_PORTAL}/signup`);
    await page.getByRole("button", { name: "About Email", exact: true }).tap();
    await expect(page.getByRole("tooltip")).toHaveText(
      "For sign-in and notifications. Never shown on your profile.",
    );
  } finally {
    await context.close();
  }
});
