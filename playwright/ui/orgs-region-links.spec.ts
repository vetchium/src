import {
  loginOrg,
  OrgsAPI,
  orgEmailText,
  orgPassword,
  orgsIdempotencyKey,
} from "../lib/orgs-api.ts";
import { emailedLinkToken, linkPlace, ORGS_PORTAL } from "../lib/portals.ts";
import {
  cleanupPasswordResetLedger,
  expect,
  recordRegionalAPIHosts,
  test,
} from "../lib/region-ui.ts";

const token = "a".repeat(64);

const invalidLinks = [
  { name: "no country or location", query: `token=${token}` },
  { name: "no location", query: `country=SG&token=${token}` },
  {
    name: "an unknown location",
    query: `country=SG&location=nowhere&token=${token}`,
  },
  {
    name: "a location that does not hold the country",
    query: `country=DE&location=singapore&token=${token}`,
  },
  {
    name: "a duplicated country",
    query: `country=SG&country=SG&location=singapore&token=${token}`,
  },
  { name: "only the former region", query: `region=sgp&token=${token}` },
  { name: "no token", query: "country=SG&location=singapore" },
];

for (const { path, message } of [
  {
    path: "/reset-password",
    message: "This password reset link is incomplete.",
  },
  { path: "/complete-signup", message: "This signup link is incomplete." },
]) {
  for (const link of invalidLinks) {
    test(`an Orgs ${path} link with ${link.name} is shown as incomplete`, async ({
      page,
    }) => {
      const hosts = recordRegionalAPIHosts(page);
      await page.goto(`${ORGS_PORTAL}${path}?${link.query}`);
      await expect(page.getByRole("alert")).toContainText(message);
      await expect(page.getByLabel("New password")).toHaveCount(0);
      expect(hosts).toEqual([]);
    });
  }
}

test("an emailed Orgs reset link resets the password at the region it names", async ({
  context,
  org,
  page,
  request,
}) => {
  const signedUp = await org("sgp");
  const api = new OrgsAPI(request, "sgp");
  const requested = await api.post(
    "/request-password-reset",
    { domain: signedUp.domain, email_address: signedUp.emailAddress },
    { idempotencyKey: orgsIdempotencyKey() },
  );
  expect(requested.status(), await requested.text()).toBe(202);
  const email = await orgEmailText(request, signedUp.emailAddress, "Reset");
  const resetToken = emailedLinkToken(email, "/reset-password", "sgp");
  if (resetToken === undefined) throw new Error("no sgp reset link");
  const place = linkPlace("sgp", signedUp.dataCountry);
  expect(email).toContain(
    `${ORGS_PORTAL}/reset-password?${place}&token=${resetToken}`,
  );

  const hosts = recordRegionalAPIHosts(page);
  const password = orgPassword();
  try {
    await page.goto(
      `${ORGS_PORTAL}/reset-password?${place}&token=${resetToken}`,
    );
    await page.getByLabel("New password").fill(password);
    await page.getByLabel("Confirm password").fill(password);
    await page.getByRole("button", { name: "Change password" }).click();
    await expect(page.getByTestId("reset-password-done")).toBeVisible();
    expect(new Set(hosts)).toEqual(new Set(["sgp.api.vetchium.localhost"]));
    await loginOrg(api, { ...signedUp, password });

    const next = await context.newPage();
    await next.goto(`${ORGS_PORTAL}/login`);
    await expect(next.getByRole("button", { name: "Sign in" })).toBeDisabled();
  } finally {
    cleanupPasswordResetLedger("orgs", "sgp", resetToken);
  }
});
