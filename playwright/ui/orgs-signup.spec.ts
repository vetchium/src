import { expect, type Page, test } from "@playwright/test";
import {
  currentTermsVersion,
  type RequestSignupRequest,
} from "typespec/orgs/auth/signup";
import {
  deleteOrgVerificationRecord,
  setOrgVerificationRecord,
  uniqueOrgDomain,
} from "../lib/dev-dns.ts";
import {
  cleanupOrg,
  OrgsAPI,
  orgEmailText,
  orgPassword,
  orgSQL,
  recordValue,
  requestOrgSignup,
  type SignedUpOrg,
  signupOrg,
  signupToken,
} from "../lib/orgs-api.ts";
import { linkPlace, ORGS_PORTAL } from "../lib/portals.ts";
import { chooseOption, searchAndChooseOption } from "../lib/region-ui.ts";
import { uniqueTestID } from "../lib/test-id.ts";

// Lifecycle tests wait for the CI re-verification timings (2s checks, 8s
// grace), which is longer than the default budget.
test.describe.configure({ timeout: 90_000 });

test("old two-step signup links open the single signup page", async ({
  page,
}) => {
  await page.goto(`${ORGS_PORTAL}/signup/IN/en-US/details?region=ind1`);
  await expect(page).toHaveURL(`${ORGS_PORTAL}/signup`);
  await expect(page.getByRole("button", { name: /Continue in/ })).toHaveCount(
    0,
  );
  await expect(countryField(page)).toBeFocused();
  await expect(page.getByTestId("signup-location")).toHaveCount(0);
});

test("sign-in focuses the first field that is still empty", async ({
  page,
}) => {
  await page.goto(`${ORGS_PORTAL}/login`);
  await expect(page.getByLabel("Organization domain")).toBeFocused();

  await page.goto(`${ORGS_PORTAL}/login?domain=example.com`);
  await expect(page.getByLabel("Email address")).toBeFocused();
});

const countryField = (page: Page) =>
  page.getByRole("combobox", { name: "Country" });

const storedIn = (location: string) =>
  `Your organization's data will be stored in ${location}.`;

async function signIn(
  page: Page,
  org: Pick<SignedUpOrg, "domain" | "emailAddress" | "password">,
) {
  await page.goto(`${ORGS_PORTAL}/login?domain=${org.domain}`);
  await expect(page.getByLabel("Organization domain")).toHaveValue(org.domain);
  await page.getByLabel("Email address").fill(org.emailAddress);
  await page.getByLabel("Password", { exact: true }).fill(org.password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

test("signup states where the data is stored, and asks only when the country has two locations", async ({
  page,
}) => {
  const requests: string[] = [];
  await page.route("**/api/orgs/request-signup", async (route) => {
    if (route.request().method() === "POST") {
      requests.push(new URL(route.request().url()).host);
    }
    await route.fulfill({
      status: 202,
      headers: { "Access-Control-Allow-Origin": ORGS_PORTAL },
    });
  });
  await page.goto(`${ORGS_PORTAL}/signup`);
  const storage = page.getByTestId("signup-location");
  const location = page.getByRole("combobox", {
    name: "Location of your data",
  });

  await searchAndChooseOption(page, countryField(page), "Malaysia");
  await expect(storage).toHaveText(storedIn("Singapore"));
  await expect(location).toHaveCount(0);

  // Two tenants hold Canada in CI; the table lists the preferred one first.
  await searchAndChooseOption(page, countryField(page), "Canada");
  const main = page.getByRole("main");
  await expect(main.getByTitle("US East", { exact: true })).toBeVisible();
  await expect(storage).toHaveCount(0);
  await chooseOption(page, location, "Singapore");
  await expect(main.getByTitle("Singapore", { exact: true })).toBeVisible();

  await page.getByLabel("Organization domain").fill("example.com");
  await page.getByLabel("Your email address").fill("it");
  await page.getByRole("button", { name: "Send signup emails" }).click();
  await expect(page.getByTestId("signup-sent")).toBeVisible();
  expect(requests).toEqual(["sgp.api.vetchium.localhost"]);
});

test("the page after signup says what to do, and lets a wrong address be corrected", async ({
  page,
}) => {
  const requests: RequestSignupRequest[] = [];
  await page.route("**/api/orgs/request-signup", async (route) => {
    if (route.request().method() === "POST") {
      requests.push(route.request().postDataJSON() as RequestSignupRequest);
    }
    await route.fulfill({
      status: 202,
      headers: { "Access-Control-Allow-Origin": ORGS_PORTAL },
    });
  });
  await page.goto(`${ORGS_PORTAL}/signup`);
  await searchAndChooseOption(page, countryField(page), "Singapore");
  const domain = page.getByLabel("Organization domain");
  const localPart = page.getByLabel("Your email address");
  await domain.fill("example.com");
  await localPart.fill("typo");
  await page.getByRole("button", { name: "Send signup emails" }).click();

  const sent = page.getByTestId("signup-sent");
  await expect(
    page.getByRole("heading", { name: "Check your email" }),
  ).toBeFocused();
  // The form's title and its sign-in link are gone with the form.
  await expect(page.getByRole("heading", { level: 1 })).toHaveCount(1);
  await expect(page.getByText("Already signed up?")).toHaveCount(0);
  await expect(
    sent.getByText("We are sending two emails to typo@example.com."),
  ).toBeVisible();
  await expect(sent).toContainText("Publish the DNS record");
  await expect(sent).toContainText("Add it to the DNS for example.com");
  await expect(sent).toContainText("Open the private signup link");
  await expect(sent.getByRole("button")).toHaveText(["Correct it"]);

  await sent.getByRole("button", { name: "Correct it" }).click();
  await expect(domain).toBeFocused();
  await expect(domain).toHaveValue("example.com");
  await expect(localPart).toHaveValue("typo");
  await expect(page.getByTestId("signup-location")).toHaveText(
    storedIn("Singapore"),
  );
  await localPart.fill("right");
  await page.getByRole("button", { name: "Send signup emails" }).click();
  await expect(sent).toContainText("right@example.com");
  expect(requests.map((request) => request.email_address)).toEqual([
    "typo@example.com",
    "right@example.com",
  ]);
});

// Both data countries of one tenant.
for (const [code, countryName] of [
  ["SG", "Singapore"],
  ["MY", "Malaysia"],
] as const) {
  test(`signs an Org of ${countryName} up, proves DNS, and signs in`, async ({
    page,
    request,
  }) => {
    const domain = uniqueOrgDomain();
    const emailAddress = `it@${domain}`;
    try {
      await page.goto(`${ORGS_PORTAL}/signup`);

      // The page explains the DNS proof before anything is sent.
      await expect(
        page.getByText("you publish a DNS record that we email to you", {
          exact: false,
        }),
      ).toBeVisible();
      const localPart = page.getByLabel("Your email address");
      const domainField = page.getByLabel("Organization domain");
      await domainField.fill(domain.toUpperCase());
      // The country is required, so nothing is sent until it is chosen.
      const requests: string[] = [];
      page.on("request", (sent) => {
        if (sent.url().endsWith("/api/orgs/request-signup"))
          requests.push(sent.url());
      });
      await page.getByRole("button", { name: "Send signup emails" }).click();
      await expect(
        page.getByText("This field is required.").first(),
      ).toBeVisible();
      expect(requests).toHaveLength(0);
      await searchAndChooseOption(page, countryField(page), countryName);
      await expect(page.getByTestId("signup-location")).toHaveText(
        storedIn("Singapore"),
      );
      await expect(page.getByTestId("signup-email-domain")).toHaveText(
        `@${domain}`,
      );
      await localPart.fill("it");
      await page.getByRole("button", { name: "Send signup emails" }).click();
      const sent = page.getByTestId("signup-sent");
      await expect(sent).toContainText(emailAddress);
      await expect(countryField(page)).toHaveCount(0);

      const value = recordValue(
        await orgEmailText(request, emailAddress, "DNS record"),
      );
      const linkEmail = await orgEmailText(request, emailAddress, "Complete");
      const signupLink = `${ORGS_PORTAL}/complete-signup?${linkPlace("sgp", code)}&token=${signupToken(linkEmail, "sgp")}`;
      expect(linkEmail).toContain(signupLink);
      await page.goto(signupLink);
      await expect(page.getByTestId("dns-record-name")).toHaveText(
        `_vetchium.${domain}`,
      );
      await expect(page.getByTestId("dns-record-value")).toHaveText(value);

      // The browser's lookup only advises; submitting stays possible.
      const recordCheck = page.getByTestId("signup-record-check");
      await expect(recordCheck).toHaveAttribute("data-result", "absent");
      const password = orgPassword();
      await page.getByLabel("Organization name").fill("Browser Org");
      await page.getByLabel("New password").fill(password);
      await page.getByLabel("Confirm password").fill(password);
      const submit = page.getByRole("button", {
        name: "Verify domain and create organization",
      });
      await submit.click();
      await expect(
        page.getByText("Accept the terms to create the organization."),
      ).toBeVisible();
      const terms = page.getByRole("link", {
        name: "Read the terms for organizations (opens in a new tab)",
      });
      await expect(terms).toHaveAttribute("href", "/terms");
      await expect(terms).toHaveAttribute("target", "_blank");
      await page
        .getByRole("checkbox", {
          name: "I accept the terms for organizations on this organization's behalf.",
        })
        .check();
      await submit.click();
      await expect(
        page.getByText("The TXT record is not visible yet", { exact: false }),
      ).toBeVisible();

      await setOrgVerificationRecord(domain, [value]);
      await recordCheck.getByRole("button", { name: "Check again" }).click();
      await expect(recordCheck).toHaveAttribute("data-result", "present");
      await submit.click();
      await expect(page).toHaveURL(`${ORGS_PORTAL}/login?domain=${domain}`);

      await signIn(page, { domain, emailAddress, password });
      await expect(page).toHaveURL(`${ORGS_PORTAL}/`);
      await page.goto(`${ORGS_PORTAL}/company`);
      await expect(
        page.getByLabel("Company name", { exact: true }),
      ).toHaveValue("Browser Org");
      await expect(page.getByTestId("domain-name")).toHaveText(domain);
      await expect(page.getByTestId("domain-state")).toHaveAttribute(
        "data-state",
        "verified",
      );
    } finally {
      await deleteOrgVerificationRecord(domain);
      cleanupOrg(domain);
    }
  });
}

test("the signup form validates the domain and the address's local part", async ({
  page,
}) => {
  await page.goto(`${ORGS_PORTAL}/signup`);
  const domain = page.getByLabel("Organization domain");
  const localPart = page.getByLabel("Your email address");
  const send = page.getByRole("button", { name: "Send signup emails" });

  await send.click();
  await expect(page.getByText("This field is required.").first()).toBeVisible();

  await domain.fill("https://www.example.com");
  await expect(
    page.getByText("Enter a domain such as example.com", { exact: false }),
  ).toBeVisible();
  // The address can be typed before the domain is right.
  await localPart.fill("it");
  await expect(page.getByTestId("signup-email-domain")).toHaveText(
    "@your domain",
  );

  await domain.fill(uniqueOrgDomain());
  await localPart.fill("it@elsewhere.example");
  await expect(
    page.getByText("Enter only the part before the @."),
  ).toBeVisible();
  await localPart.fill("it..ops");
  await expect(page.getByText("Enter a valid email address.")).toBeVisible();
  await localPart.fill("it");
  await expect(page.getByText("Enter a valid email address.")).toBeHidden();
});

test("the signup form shows a domain the region refuses", async ({ page }) => {
  await page.goto(`${ORGS_PORTAL}/signup`);
  await page.getByLabel("Organization domain").fill("gmail.com");
  await page.getByLabel("Your email address").fill(uniqueTestID("it"));
  await searchAndChooseOption(page, countryField(page), "Singapore");
  await page.getByRole("button", { name: "Send signup emails" }).click();
  await expect(
    page.getByText("This domain cannot sign an organization up", {
      exact: false,
    }),
  ).toBeVisible();
  await expect(page.getByTestId("signup-sent")).toHaveCount(0);
});

test("the completion page still submits when the browser cannot check DNS", async ({
  page,
  request,
}) => {
  const domain = uniqueOrgDomain();
  try {
    const { token, value } = await requestOrgSignup(
      new OrgsAPI(request),
      domain,
    );
    await page.route("http://doh.vetchium.localhost/**", (route) =>
      route.fulfill({ status: 502 }),
    );
    await page.goto(
      `${ORGS_PORTAL}/complete-signup?${linkPlace("sgp")}&token=${token}`,
    );
    await expect(page.getByTestId("signup-record-check")).toHaveAttribute(
      "data-result",
      "inconclusive",
    );

    await setOrgVerificationRecord(domain, [value]);
    const password = orgPassword();
    await page.getByLabel("Organization name").fill("Unchecked Org");
    await page
      .getByRole("checkbox", {
        name: "I accept the terms for organizations on this organization's behalf.",
      })
      .check();
    await page.getByLabel("New password").fill(password);
    await page.getByLabel("Confirm password").fill(password);
    await page
      .getByRole("button", { name: "Verify domain and create organization" })
      .click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/login?domain=${domain}`);
  } finally {
    await deleteOrgVerificationRecord(domain);
    cleanupOrg(domain);
  }
});

test("a failing domain shows the record and recovers with check-now", async ({
  page,
  request,
}) => {
  const org = await signupOrg(new OrgsAPI(request));
  try {
    await signIn(page, org);
    await expect(page).toHaveURL(`${ORGS_PORTAL}/`);
    await deleteOrgVerificationRecord(org.domain);
    const banner = page.getByTestId("domain-failing-banner");
    await expect(async () => {
      await page.reload();
      await expect(banner).toBeVisible({ timeout: 1_000 });
    }).toPass({ timeout: 30_000 });
    await expect(banner).toContainText(org.value);

    await setOrgVerificationRecord(org.domain, [org.value]);
    await banner.getByRole("button", { name: "Check now" }).click();
    await expect(banner).toBeHidden();
    await page.goto(`${ORGS_PORTAL}/company`);
    await expect(page.getByTestId("domain-state")).toHaveAttribute(
      "data-state",
      "verified",
    );
  } finally {
    await deleteOrgVerificationRecord(org.domain);
    cleanupOrg(org.domain);
  }
});

test("a suspended Org can only restore its domain", async ({
  page,
  request,
}) => {
  const org = await signupOrg(new OrgsAPI(request));
  try {
    await deleteOrgVerificationRecord(org.domain);
    await expect
      .poll(
        () =>
          orgSQL(
            `SELECT o.org_state || ' ' || d.domain_state FROM vetchium.orgs o
             JOIN vetchium.org_domains d USING (org_did)
             WHERE d.domain = '${org.domain}'`,
          ),
        { timeout: 45_000 },
      )
      .toBe("suspended released");

    await signIn(page, org);
    await expect(page).toHaveURL(`${ORGS_PORTAL}/restore-domain`);
    await expect(page.getByTestId("restore-domain")).toContainText(org.value);
    await page.goto(`${ORGS_PORTAL}/`);
    await expect(page).toHaveURL(`${ORGS_PORTAL}/restore-domain`);

    await setOrgVerificationRecord(org.domain, [org.value]);
    await page.getByRole("button", { name: "Check now" }).click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/`);
    await page.goto(`${ORGS_PORTAL}/company`);
    await expect(page.getByTestId("domain-state")).toHaveAttribute(
      "data-state",
      "verified",
    );
  } finally {
    await deleteOrgVerificationRecord(org.domain);
    cleanupOrg(org.domain);
  }
});

test("the security page asks for the password when the session is old", async ({
  page,
  request,
}) => {
  const org = await signupOrg(new OrgsAPI(request));
  try {
    await signIn(page, org);
    await expect(page).toHaveURL(`${ORGS_PORTAL}/`);
    await page.goto(`${ORGS_PORTAL}/security`);
    await expect(
      page.getByRole("button", { name: "Set up authenticator app" }),
    ).toBeVisible();

    orgSQL(
      `UPDATE vetchium.org_sessions
       SET created_at = now() - interval '10 minutes',
           authenticated_at = now() - interval '10 minutes'
       WHERE org_user_id IN (
         SELECT org_user_id FROM vetchium.org_users
         WHERE email_address = '${org.emailAddress}'
       )`,
    );
    await page.goto(`${ORGS_PORTAL}/`);
    await page.reload();
    await page.goto(`${ORGS_PORTAL}/security`);
    await expect(page).toHaveURL(/\/reauthenticate\?returnTo=/);
    await page.getByLabel("Password").fill(org.password);
    await page.getByRole("button", { name: "Continue" }).click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/account`);
  } finally {
    await deleteOrgVerificationRecord(org.domain);
    cleanupOrg(org.domain);
  }
});

test("the terms page shows the version a new Org accepts", async ({ page }) => {
  await page.goto(`${ORGS_PORTAL}/terms`);
  await expect(
    page.getByRole("heading", { name: "Terms for organizations", level: 1 }),
  ).toBeVisible();
  await expect(page.getByTestId("terms-version")).toHaveText(
    `Version ${currentTermsVersion}`,
  );
  await expect(page.getByRole("alert")).toContainText("Placeholder text");
});
