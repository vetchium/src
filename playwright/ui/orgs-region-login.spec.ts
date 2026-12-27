import { accountMenu } from "../lib/orgs-ui.ts";
import { ORGS_PORTAL, rememberRegion } from "../lib/portals.ts";
import {
  chooseRegion,
  expect,
  expectSelectedRegion,
  recordRegionalAPIHosts,
  regionPicker,
  test,
} from "../lib/region-ui.ts";

test("Org sign-in requires a fresh region choice despite saved preferences and links", async ({
  context,
  page,
}) => {
  await rememberRegion(context, "orgs", "sgp");
  const hosts = recordRegionalAPIHosts(page);
  for (const query of [
    "",
    "?region=deu",
    "?region=nowhere",
    "?region=deu&region=deu",
  ]) {
    await page.goto(`${ORGS_PORTAL}/login${query}`);
    await expect(regionPicker(page)).toBeVisible();
    await expect(regionPicker(page).locator("..")).not.toHaveAttribute(
      "title",
      /\((sgp|deu|usa1|ind1)\)$/,
    );
    const submit = page.getByRole("button", { name: "Sign in" });
    await expect(submit).toBeDisabled();
    await page.getByLabel("Organization domain").fill("unknown.example");
    await page.getByLabel("Email address").fill("unknown@example.com");
    const password = page.getByLabel("Password", { exact: true });
    await password.fill("Wrong-password");
    await expect(submit).toBeDisabled();
    await password.press("Enter");
    await chooseRegion(page, "deu");
    await expectSelectedRegion(page, "deu");
    await expect(submit).toBeEnabled();
  }
  expect(hosts).toEqual([]);
});

test("Org sign-in never preselects a region from browser locale", async ({
  browser,
}) => {
  for (const locale of ["de-DE", "en-IN", "en-US", "ja-JP", "en"]) {
    const context = await browser.newContext({ locale });
    try {
      const page = await context.newPage();
      await page.goto(`${ORGS_PORTAL}/login`);
      await expect(
        page.getByRole("combobox").first().locator(".."),
      ).not.toHaveAttribute("title", /\((sgp|deu|usa1|ind1)\)$/);
      await expect(
        page.getByRole("button", {
          name: locale === "de-DE" ? "Anmelden" : "Sign in",
          exact: true,
        }),
      ).toBeDisabled();
    } finally {
      await context.close();
    }
  }
});

test("an Org sign-in fails identically for wrong region and password and needs an explicit correction", async ({
  context,
  org,
  page,
}) => {
  const signedUp = await org("sgp");
  const hosts = recordRegionalAPIHosts(page);
  await page.goto(`${ORGS_PORTAL}/login`);
  await chooseRegion(page, "usa1");
  await page.getByLabel("Organization domain").fill(signedUp.domain);
  await page.getByLabel("Email address").fill(signedUp.emailAddress);
  await page.getByLabel("Password", { exact: true }).fill(signedUp.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  const alert = page.getByRole("alert");
  const failure =
    "The organization domain, email address, or password is incorrect, or the selected region is wrong.";
  await expect(alert).toContainText(failure);
  await expectSelectedRegion(page, "usa1");
  expect(new Set(hosts)).toEqual(new Set(["usa1.api.vetchium.localhost"]));
  await expect(
    page.getByRole("button", { name: "Continue to that region" }),
  ).toHaveCount(0);
  await chooseRegion(page, "sgp");
  await expect(alert).toHaveCount(0);
  await expect(page.getByLabel("Organization domain")).toHaveValue(
    signedUp.domain,
  );
  await expect(page.getByLabel("Email address")).toHaveValue(
    signedUp.emailAddress,
  );
  await page
    .getByLabel("Password", { exact: true })
    .fill(`Wrong-${signedUp.password}`);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(alert).toContainText(failure);
  hosts.length = 0;
  await page.getByLabel("Password", { exact: true }).fill(signedUp.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(`${ORGS_PORTAL}/`);
  await expect(accountMenu(page)).toHaveAccessibleName(
    `Account menu for ${signedUp.emailAddress}`,
  );
  expect(new Set(hosts)).toEqual(new Set(["sgp.api.vetchium.localhost"]));
  const next = await context.newPage();
  await next.goto(`${ORGS_PORTAL}/login`);
  await expect(next.getByRole("button", { name: "Sign in" })).toBeDisabled();
});
