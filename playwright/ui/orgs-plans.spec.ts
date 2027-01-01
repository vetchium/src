import { expect, test } from "../lib/admin-fixtures.ts";
import { addOrgMember, inviteeAddress, orgSQL } from "../lib/orgs-api.ts";
import {
  chooseWorkspace,
  sidebarPage,
  signIn,
  signOut,
  withOrg,
} from "../lib/orgs-ui.ts";
import { ORGS_PORTAL } from "../lib/portals.ts";

test.describe.configure({ timeout: 90_000 });

test("Plans opens from the sidebar on every plan, its price, and its action", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org) => {
    await signIn(page, org);
    await chooseWorkspace(page, "Administration");
    await sidebarPage(page, "Plans").click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/plans`);
    await expect(
      page.getByRole("heading", { name: "Plans", level: 1 }),
    ).toBeVisible();
    await expect(page.getByTestId("current-plan")).toHaveText("Free");
    await expect(page.getByTestId("current-subscription")).toContainText(
      "1 of 5 seats used",
    );

    const free = page.getByTestId("plan-org-free-tier");
    const silver = page.getByTestId("plan-org-silver-tier");
    const gold = page.getByTestId("plan-org-gold-tier");
    await expect(
      page.getByRole("columnheader", { name: "Free Current" }),
    ).toBeVisible();
    await expect(free).toContainText("0");
    await expect(free.getByRole("button")).toHaveCount(0);
    await expect(silver).toContainText("50");
    await expect(silver.getByRole("button")).toHaveText("Upgrade");
    await expect(gold).toContainText("200");
    await expect(gold.getByRole("button")).toHaveText("Upgrade");

    // The feature rows need no click to show.
    const listings = page.getByRole("row", { name: /Marketplace Listings/ });
    await expect(listings.getByRole("cell")).toHaveText([
      "Not included",
      "Included",
      "Included",
    ]);
    await expect(
      page.getByRole("row", { name: /AI credits per month/ }).getByRole("cell"),
    ).toHaveText(["Not included", "Not included", "100,000"]);

    await page.getByRole("radio", { name: "Annual", exact: true }).focus();
    await page.keyboard.press("Space");
    await expect(silver).toContainText("550");
    await expect(gold).toContainText("2,200");
  });
});

test("Plans confirms an immediate change with what it changes", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org) => {
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/plans`);
    const gold = page.getByTestId("plan-org-gold-tier");
    const dialog = page.getByRole("dialog");
    await gold.getByRole("button", { name: "Upgrade" }).click();
    await expect(dialog).toContainText("applies immediately");
    await expect(dialog).toContainText("5 → ");
    await expect(dialog).toContainText("Not included → Included");
    await dialog.getByRole("button", { name: "Go back" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(page.getByTestId("current-plan")).toHaveText("Free");

    await gold.getByRole("button", { name: "Upgrade" }).click();
    await dialog.getByRole("button", { name: "Upgrade" }).click();
    await expect(page.getByText("Plan updated")).toBeVisible();
    await expect(page.getByTestId("current-plan")).toHaveText("Gold · Monthly");
    await expect(gold.getByRole("button")).toHaveCount(0);

    await page
      .getByTestId("plan-org-silver-tier")
      .getByRole("button", { name: "Downgrade" })
      .click();
    await dialog.getByRole("button", { name: "Downgrade" }).click();
    await expect(page.getByTestId("current-plan")).toHaveText(
      "Silver · Monthly",
    );
  });
});

test("Plans reports a change the server refuses and keeps the plan", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org) => {
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/plans`);
    await page
      .getByTestId("plan-org-silver-tier")
      .getByRole("button", { name: "Upgrade" })
      .click();
    // The Org is suspended after the page loaded, so only the server knows.
    orgSQL(
      `UPDATE vetchium.orgs SET org_state='suspended', suspended_at=now() WHERE org_did=(SELECT org_did FROM vetchium.org_domains WHERE domain='${org.domain}')`,
    );
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("button", { name: "Upgrade" }).click();
    await expect(dialog.getByRole("alert")).toBeVisible();
    await expect(page.getByTestId("current-plan")).toHaveText("Free");
  });
});

test("Plans requires permission and offers no change to a suspended organization", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const member = await addOrgMember(
      api,
      owner,
      org.domain,
      inviteeAddress(org.domain),
      [],
    );
    await signIn(page, member);
    await page.goto(`${ORGS_PORTAL}/plans`);
    await expect(
      page.getByRole("heading", { name: "Plans", level: 1 }),
    ).toHaveCount(0);
    await expect(page.getByTestId("current-subscription")).toHaveCount(0);
    await signOut(page);
    await signIn(page, org);
    orgSQL(
      `UPDATE vetchium.orgs SET org_state='suspended', suspended_at=now() WHERE org_did=(SELECT org_did FROM vetchium.org_domains WHERE domain='${org.domain}')`,
    );
    await page.goto(`${ORGS_PORTAL}/plans`);
    await expect(page.getByTestId("current-subscription")).toBeVisible();
    await expect(
      page.getByText(
        "The plan cannot be changed while the organization is suspended.",
      ),
    ).toBeVisible();
    const gold = page.getByTestId("plan-org-gold-tier");
    await expect(gold).toBeVisible();
    await expect(gold.getByRole("button")).toHaveCount(0);
  });
});

test("Plans and Company work in German with keyboard navigation", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org) => {
    await signIn(page, org);
    await page.getByRole("combobox", { name: "Select language" }).click();
    await page.getByRole("option", { name: "Deutsch (Deutschland)" }).click();
    await page.goto(`${ORGS_PORTAL}/plans`);
    await expect(
      page.getByRole("heading", { name: "Tarife", level: 1 }),
    ).toBeVisible();
    await page
      .getByTestId("plan-org-gold-tier")
      .getByRole("button", { name: "Upgrade" })
      .focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("Zu Gold (Monatlich) wechseln?");
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await page.goto(`${ORGS_PORTAL}/company`);
    await page
      .getByLabel("Unternehmensname", { exact: true })
      .fill("Beispiel GmbH");
    await page.getByRole("button", { name: "Speichern", exact: true }).click();
    // Leaving before the save answers would read the old name.
    await expect(page.getByText("Unternehmensdaten gespeichert")).toBeVisible();
    await page.reload();
    await expect(
      page.getByLabel("Unternehmensname", { exact: true }),
    ).toHaveValue("Beispiel GmbH");
  });
});

test("Plans explains a seat-blocked downgrade and treats interval changes separately", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    await api.setSubscriptionPlan(owner, {
      plan_oid: "org-silver-tier",
      billing_interval: "month",
    });
    await api.inviteUsers(owner, {
      email_addresses: Array.from({ length: 5 }, () =>
        inviteeAddress(org.domain),
      ),
    });
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/plans`);
    const silver = page.getByTestId("plan-org-silver-tier");
    await expect(silver.getByRole("button")).toHaveCount(0);
    await page
      .getByTestId("plan-org-free-tier")
      .getByRole("button", { name: "Switch to Free" })
      .click();
    const dialog = page.getByRole("dialog");
    await expect(
      dialog.getByRole("button", { name: "Switch to Free" }),
    ).toBeDisabled();
    await expect(dialog.getByRole("link", { name: "People" })).toBeVisible();
    await dialog.getByRole("button", { name: "Go back" }).click();
    await page.getByRole("radio", { name: "Annual", exact: true }).focus();
    await page.keyboard.press("Space");
    await silver.getByRole("button", { name: "Switch to annual" }).click();
    await dialog.getByRole("button", { name: "Switch to annual" }).click();
    await expect(page.getByTestId("current-plan")).toHaveText(
      "Silver · Annual",
    );
  });
});

test("Plans shows one card per plan on a phone", async ({ page, request }) => {
  await withOrg(request, async (org) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/plans`);
    await expect(
      page.getByRole("heading", { name: "Gold", level: 2 }),
    ).toBeVisible();
    await expect(page.getByRole("columnheader")).toHaveCount(0);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth - window.innerWidth,
      ),
    ).toBeLessThanOrEqual(0);
    await page
      .getByTestId("plan-org-silver-tier")
      .getByRole("button", { name: "Upgrade" })
      .click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Upgrade" })
      .click();
    await expect(page.getByTestId("current-plan")).toHaveText(
      "Silver · Monthly",
    );
  });
});
