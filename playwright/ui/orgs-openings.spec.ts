import type { Page } from "@playwright/test";
import type { OpeningContent } from "typespec/common/openings";
import type { OrgOpening } from "typespec/orgs/openings/types";
import { InternalServerError } from "typespec/problem/details";
import { expect, test } from "../lib/admin-fixtures.ts";
import { deleteOrgVerificationRecord } from "../lib/dev-dns.ts";
import {
  addOrgMember,
  cleanupOrg,
  loginOrg,
  OrgsAPI,
  orgSQL,
  type SignedUpOrg,
  signupOrg,
} from "../lib/orgs-api.ts";
import { accountMenu, editorSteps, openEditorStep } from "../lib/orgs-ui.ts";
import { ORGS_PORTAL } from "../lib/portals.ts";
import { chooseOption, chooseRegion } from "../lib/region-ui.ts";

const completeContent: OpeningContent = {
  title: "Opening engineer",
  description: "Build reliable services",
  language: "en",
  employing_country: "SG",
  work_arrangement: "on_site",
  employment_type: "full_time",
  positions: 1,
};

async function createCompleteOpening(
  api: OrgsAPI,
  token: string,
  teamEmail: string,
) {
  const response = await api.createOpening(token, {
    content: completeContent,
    hiring_manager_email: teamEmail,
    recruiter_email: teamEmail,
    team_member_emails: [],
  });
  expect(response.status(), await response.text()).toBe(201);
  return (await response.json()) as OrgOpening;
}

async function confirmOpeningAction(page: Page, name: string, note?: string) {
  await page.getByRole("button", { name, exact: true }).click();
  const dialog = page.getByRole("dialog");
  if (note !== undefined)
    await dialog.getByRole("textbox", { name: "Note" }).fill(note);
  await dialog
    .getByRole("button", { name: /^(Confirm|Submit for approval)$/ })
    .click();
}

test.describe.configure({ timeout: 90_000 });

async function signIn(
  page: Page,
  user: Pick<SignedUpOrg, "domain" | "emailAddress" | "password">,
) {
  await page.goto(`${ORGS_PORTAL}/login?domain=${user.domain}`);
  await page.getByLabel("Email address").fill(user.emailAddress);
  await page.getByLabel("Password", { exact: true }).fill(user.password);
  await chooseRegion(page, "sgp");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(accountMenu(page)).toBeVisible();
}

async function withOrg(
  request: ConstructorParameters<typeof OrgsAPI>[0],
  body: (org: SignedUpOrg, api: OrgsAPI, owner: string) => Promise<void>,
) {
  const api = new OrgsAPI(request);
  const org = await signupOrg(api);
  try {
    await body(org, api, await loginOrg(api, org));
  } finally {
    await deleteOrgVerificationRecord(org.domain);
    cleanupOrg(org.domain);
  }
}

test("creates a partial draft, previews Markdown, edits, duplicates, and discards", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/new`);
    await page.getByRole("textbox", { name: "Title" }).fill("Draft engineer");
    await page
      .getByRole("textbox", { name: "Description" })
      .fill("**Important** <script>bad</script>");
    await openEditorStep(page, "Location");
    await page
      .getByRole("textbox", { name: "Location details" })
      .fill("<script>plain</script>");
    await page.getByRole("tab", { name: "Candidate preview" }).click();
    await expect(page.getByText("Important", { exact: true })).toBeVisible();
    await expect(
      page.getByText("Important <script>bad</script>"),
    ).toBeVisible();
    await expect(
      page.getByRole("tabpanel").getByText("<script>plain</script>"),
    ).toBeVisible();
    await expect(page.locator("script", { hasText: "plain" })).toHaveCount(0);
    await page.getByRole("button", { name: "Create draft" }).click();
    await expect(page).toHaveURL(/\/openings\/1$/);
    await expect(page.getByText("Draft engineer").first()).toBeVisible();
    const read = await api.getOpening(owner, { opening_number: 1 });
    expect(read.status()).toBe(200);
    expect((await read.json()) as OrgOpening).toMatchObject({
      state: "draft",
      working_content: { title: "Draft engineer" },
    });

    await page.getByRole("button", { name: "Edit", exact: true }).click();
    await page.getByRole("textbox", { name: "Title" }).fill("Edited engineer");
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page).toHaveURL(/\/openings\/1$/);
    await expect(
      page.getByRole("heading", { name: /Edited engineer/, level: 1 }),
    ).toBeVisible();

    await page.getByRole("button", { name: "Duplicate" }).click();
    await expect(page).toHaveURL(/\/openings\/2$/);
    await expect(
      page.getByRole("heading", { name: /Edited engineer/, level: 1 }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Discard draft" }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Discard draft" })
      .click();
    // The header and the side panel both show the state.
    await expect(
      page.getByText("Discarded", { exact: true }).first(),
    ).toBeVisible();
  });
});

test("list filters and keyset pagination show only requested states", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    for (let index = 0; index < 25; index++) {
      const response = await api.createOpening(owner, {
        content: { title: `Opening ${index}` },
        team_member_emails: [],
      });
      expect(response.status()).toBe(201);
    }
    orgSQL(`INSERT INTO vetchium.org_openings (org_opening_id, org_did, opening_number, created_by, country_shard_id)
      SELECT gen_random_uuid(), o.org_did, 26, u.org_user_id, o.country_shard_id FROM vetchium.orgs AS o
      JOIN vetchium.org_domains AS d ON d.org_did = o.org_did
      JOIN vetchium.org_users AS u ON u.org_did = o.org_did
      WHERE d.domain = '${org.domain}' AND u.email_address = '${org.emailAddress}'`);
    orgSQL(
      `UPDATE vetchium.orgs SET next_opening_number = 27 WHERE org_did = (SELECT org_did FROM vetchium.org_domains WHERE domain = '${org.domain}')`,
    );
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings`);
    await expect(page.getByRole("table")).toBeVisible();
    await expect(
      page.getByText("Openings created in the last 365 days: 26 of 25"),
    ).toBeVisible();
    await page.getByRole("button", { name: "Next" }).click();
    await expect(
      page.getByRole("row").filter({ hasText: "Opening 0" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Previous" }).click();
    await page
      .getByRole("searchbox", { name: "Search title" })
      .fill("Opening 17");
    await page.getByRole("searchbox", { name: "Search title" }).press("Enter");
    await expect(
      page.getByRole("row").filter({ hasText: "Opening 17" }),
    ).toBeVisible();
    await expect(
      page.getByRole("row").filter({ hasText: "Opening 16" }),
    ).toHaveCount(0);
    const discarded = await api.discardOpening(owner, {
      opening_number: 18,
      version: 1,
    });
    expect(discarded.status()).toBe(200);
    await page.getByRole("button", { name: "Clear filters" }).click();
    await page.reload();
    await expect(page.getByRole("row").filter({ hasText: "#18" })).toHaveCount(
      0,
    );
    await page.getByRole("tab", { name: "Discarded (1)" }).click();
    await expect(
      page.getByRole("row").filter({ hasText: "#18" }),
    ).toBeVisible();
  });
});

test("hiring-team readers see only their Opening; other members see an empty list", async ({
  browser,
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const reader = await addOrgMember(
      api,
      owner,
      org.domain,
      `reader@${org.domain}`,
      [],
    );
    const other = await addOrgMember(
      api,
      owner,
      org.domain,
      `other@${org.domain}`,
      [],
    );
    const created = await api.createOpening(owner, {
      content: { title: "Team only" },
      hiring_manager_email: reader.emailAddress,
      team_member_emails: [],
    });
    expect(created.status()).toBe(201);
    await signIn(page, reader);
    await page.goto(`${ORGS_PORTAL}/openings`);
    await expect(page.getByText("Team only")).toBeVisible();
    await expect(
      page.getByText("Openings created in the last 365 days: 1 of 25"),
    ).toBeVisible();
    await page.goto(`${ORGS_PORTAL}/openings/1`);
    await expect(
      page.getByRole("heading", { name: /Team only/, level: 1 }),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Edit", exact: true }),
    ).toHaveCount(0);
    const context = await browser.newContext();
    try {
      const guest = await context.newPage();
      await signIn(guest, other);
      await guest.goto(`${ORGS_PORTAL}/openings`);
      await expect(
        guest.getByText("No Openings are available to you for these filters."),
      ).toBeVisible();
      await expect(
        guest.getByText("This information could not be loaded."),
      ).toHaveCount(0);
      await guest.goto(`${ORGS_PORTAL}/openings/1`);
      await expect(
        guest.getByText("Opening not found or unavailable."),
      ).toBeVisible();
    } finally {
      await context.close();
    }
  });
});

test("Opening managers find team members from the first letters typed", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const manager = await addOrgMember(
      api,
      owner,
      org.domain,
      `manager@${org.domain}`,
      ["org:manage_openings"],
    );
    await signIn(page, manager);
    await page.goto(`${ORGS_PORTAL}/openings/new`);
    await openEditorStep(page, "Hiring team and notes");
    const options = page.locator(
      ".ant-select-dropdown:visible .ant-select-item-option-content",
    );
    const hiringManager = page.getByRole("combobox", {
      name: "Hiring manager",
    });
    await hiringManager.fill("MAN");
    await expect(
      options.filter({ hasText: manager.emailAddress }),
    ).toBeVisible();
    await expect(options.filter({ hasText: org.emailAddress })).toHaveCount(0);
    await options.filter({ hasText: manager.emailAddress }).click();
    await expect(hiringManager).toHaveValue(manager.emailAddress);

    // Each field searches on its own: the recruiter's starts unfiltered.
    await page.getByRole("combobox", { name: "Recruiter" }).click();
    await expect(options.filter({ hasText: org.emailAddress })).toBeVisible();
    await expect(
      options.filter({ hasText: manager.emailAddress }),
    ).toBeVisible();
  });
});

/** Runs each animation frame callback at once, so one that expects a render
 * first fails every time. One requested by another still waits for a frame,
 * so animation loops end. */
async function runFramesBeforeRenders(page: Page) {
  await page.evaluate(() => {
    const nextFrame = window.requestAnimationFrame.bind(window);
    let inFrame = false;
    window.requestAnimationFrame = (callback) => {
      if (inFrame) return nextFrame(callback);
      inFrame = true;
      try {
        callback(performance.now());
      } finally {
        inFrame = false;
      }
      return 0;
    };
  });
}

test("a failed save focuses a hidden field even when a frame comes before the render", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const created = await api.createOpening(owner, {
      content: {
        ...completeContent,
        questions: [
          {
            text: "Notice period in days?",
            type: "number",
            required: true,
            min: 0,
            max: 90,
          },
        ],
      },
      team_member_emails: [],
    });
    expect(created.status(), await created.text()).toBe(201);
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/1/edit`);
    await openEditorStep(page, "Application questions");
    const question = page.getByRole("button", {
      name: /1\. Notice period in days\?/,
    });
    await question.click();
    const smallest = page.getByRole("spinbutton", { name: "Smallest answer" });
    const largest = page.getByRole("spinbutton", { name: "Largest answer" });
    await smallest.fill("100");
    await question.click();
    await expect(largest).toBeHidden();
    await page.getByRole("tab", { name: "Candidate preview" }).click();
    await runFramesBeforeRenders(page);

    // The field is inside a closed question, behind another tab.
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(largest).toBeFocused();

    await smallest.fill("0");
    await openEditorStep(page, "Hiring team and notes");
    const hiringManager = page.getByRole("combobox", {
      name: "Hiring manager",
    });
    await hiringManager.fill(`unknown@${org.domain}`);
    await openEditorStep(page, "Basics");
    // The server refuses a field in another section.
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(hiringManager).toBeFocused();
  });
});

test("the editor's kept errors follow a language change without losing its edits", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const created = await api.createOpening(owner, {
      content: {
        ...completeContent,
        questions: [
          {
            text: "Notice period in days?",
            type: "number",
            required: true,
            min: 0,
            max: 90,
          },
        ],
      },
      team_member_emails: [],
    });
    expect(created.status(), await created.text()).toBe(201);
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/1/edit`);
    await openEditorStep(page, "Application questions");
    await page.getByRole("button", { name: /1\. Notice period/ }).click();
    await page.getByRole("spinbutton", { name: "Smallest answer" }).fill("100");
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(
      page.getByText("Must be at least the smallest answer."),
    ).toBeVisible();

    await chooseOption(
      page,
      page.getByRole("combobox", { name: "Select language" }),
      "Deutsch (Deutschland)",
    );
    await expect(
      page.getByText("Muss mindestens der kleinsten Antwort entsprechen."),
    ).toBeVisible();
    const smallest = page.getByRole("spinbutton", { name: "Kleinste Antwort" });
    await expect(smallest).toHaveValue("100");
    await chooseOption(
      page,
      page.getByRole("combobox", { name: "Sprache auswählen" }),
      "English (United States)",
    );
    await page.getByRole("spinbutton", { name: "Smallest answer" }).fill("0");

    // A refusal's field error and alert carry the refused address.
    await openEditorStep(page, "Hiring team and notes");
    const unknown = `unknown@${org.domain}`;
    await page.getByRole("combobox", { name: "Hiring manager" }).fill(unknown);
    await page.getByRole("button", { name: "Save", exact: true }).click();
    const english = `These addresses are not active members of this organization: ${unknown}.`;
    await expect(page.getByText(english)).toHaveCount(2);

    await chooseOption(
      page,
      page.getByRole("combobox", { name: "Select language" }),
      "Deutsch (Deutschland)",
    );
    await expect(
      page.getByText(
        `Diese Adressen gehören keinen aktiven Mitgliedern dieser Organisation: ${unknown}.`,
      ),
    ).toHaveCount(2);
    await expect(page.getByText(english)).toHaveCount(0);
    await expect(
      page.getByRole("combobox", {
        name: "Einstellungsverantwortliche Person",
      }),
    ).toHaveValue(unknown);
  });
});

test("invalid team addresses and a full quota get specific messages", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org) => {
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/new`);
    await openEditorStep(page, "Hiring team and notes");
    const hiringManager = page.getByRole("combobox", {
      name: "Hiring manager",
    });
    await hiringManager.fill(`unknown@${org.domain}`);
    // A refused save shows the section holding the refused field.
    await openEditorStep(page, "Basics");
    await page.getByRole("button", { name: "Create draft" }).click();
    await expect(
      page.getByText(/not active members of this organization/).first(),
    ).toBeVisible();
    await expect(hiringManager).toBeFocused();
    await expect(
      page.getByRole("heading", { name: "Hiring team and notes", level: 3 }),
    ).toBeVisible();
    orgSQL(`INSERT INTO vetchium.org_openings (org_opening_id, org_did, opening_number, created_by, country_shard_id)
      SELECT gen_random_uuid(), o.org_did, n, u.org_user_id, o.country_shard_id FROM vetchium.orgs AS o
      JOIN vetchium.org_domains AS d ON d.org_did = o.org_did
      JOIN vetchium.org_users AS u ON u.org_did = o.org_did
      CROSS JOIN generate_series(1, 25) AS n WHERE d.domain = '${org.domain}' AND u.email_address = '${org.emailAddress}'`);
    orgSQL(
      `UPDATE vetchium.orgs SET next_opening_number = 26 WHERE org_did = (SELECT org_did FROM vetchium.org_domains WHERE domain = '${org.domain}')`,
    );
    await page.getByRole("combobox", { name: "Hiring manager" }).fill("");
    await page.getByRole("button", { name: "Create draft" }).click();
    await expect(page.getByText(/quota is full/)).toBeVisible();
  });
});

test("team edits flag invalid addresses and save valid members", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const created = await api.createOpening(owner, {
      content: { title: "Team editor" },
      hiring_manager_email: org.emailAddress,
      recruiter_email: org.emailAddress,
      team_member_emails: [],
    });
    expect(created.status()).toBe(201);
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/1/edit`);
    await openEditorStep(page, "Hiring team and notes");
    await page
      .getByRole("combobox", { name: "Hiring manager" })
      .fill(`unknown@${org.domain}`);
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(
      page.getByText(/not active members of this organization/).first(),
    ).toBeVisible();
    await page
      .getByRole("combobox", { name: "Hiring manager" })
      .fill(org.emailAddress);
    await page
      .getByRole("textbox", { name: "Internal notes" })
      .fill("Private note");
    // One save keeps both sections' edits.
    await openEditorStep(page, "Basics");
    await page.getByRole("textbox", { name: "Title" }).fill("Team editor v2");
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page).toHaveURL(/\/openings\/1$/);
    await expect(page.getByText("Private note")).toBeVisible();
    await expect(
      page.getByRole("heading", { name: /Team editor v2/, level: 1 }),
    ).toBeVisible();
  });
});

test("a new Opening starts from the Org's country and default language", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const details = await api.setCompanyDetails(owner, {
      display_name: "Playwright Org",
      country: "DE",
      default_language: "de-DE",
    });
    expect(details.status(), await details.text()).toBe(204);
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings`);
    await expect(
      page.getByRole("heading", { name: "Openings", level: 1 }),
    ).toBeVisible();

    await page.getByRole("button", { name: "New Opening" }).click();
    await expect(page.getByText("German", { exact: true })).toBeVisible();
    await page
      .getByRole("textbox", { name: "Title" })
      .fill("Prefilled engineer");
    await openEditorStep(page, "Location");
    await expect(page.getByText("Germany", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "Create draft" }).click();
    await expect(page).toHaveURL(/\/openings\/1$/);
    const read = await api.getOpening(owner, { opening_number: 1 });
    expect(read.status()).toBe(200);
    expect((await read.json()) as OrgOpening).toMatchObject({
      working_content: {
        title: "Prefilled engineer",
        language: "de",
        employing_country: "DE",
      },
    });
  });
});

test("an incomplete draft names the fields that block publication", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const created = await api.createOpening(owner, {
      content: { title: "Incomplete engineer" },
      hiring_manager_email: org.emailAddress,
      team_member_emails: [],
    });
    expect(created.status(), await created.text()).toBe(201);
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/1`);
    const gaps = page
      .getByRole("alert")
      .filter({ hasText: "Complete these fields before publishing" });
    await expect(gaps).toBeVisible();
    for (const label of [
      "Description",
      "Work arrangement",
      "Employment type",
      "Positions",
      "Recruiter",
    ]) {
      await expect(
        gaps.getByRole("listitem").filter({ hasText: label }),
      ).toBeVisible();
    }
    // The Org's country fills a new Opening's employing country.
    for (const label of ["Title", "Employing country"]) {
      await expect(
        gaps.getByRole("listitem").filter({ hasText: label }),
      ).toHaveCount(0);
    }
    await expect(
      gaps.getByRole("listitem").filter({ hasText: "Hiring manager" }),
    ).toHaveCount(0);

    // Publishing waits for those fields, and says so beside the action.
    await expect(
      page.getByRole("button", { name: "Publish", exact: true }),
    ).toBeDisabled();
    await expect(
      page.getByText("Publishing needs the fields listed above."),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Complete them in the editor" }),
    ).toHaveAttribute("href", "/openings/1/edit");
    const unchanged = await api.getOpening(owner, { opening_number: 1 });
    const current = (await unchanged.json()) as OrgOpening;
    expect(current.state).toBe("draft");

    const saved = await api.saveOpeningWorkingCopy(owner, {
      opening_number: 1,
      version: current.version,
      content: completeContent,
    });
    expect(saved.status(), await saved.text()).toBe(200);
    const team = await api.setOpeningTeam(owner, {
      opening_number: 1,
      version: ((await saved.json()) as OrgOpening).version,
      hiring_manager_email: org.emailAddress,
      recruiter_email: org.emailAddress,
      team_member_emails: [],
    });
    expect(team.status(), await team.text()).toBe(200);
    await page.reload();
    await expect(
      page.getByRole("button", { name: "Publish", exact: true }),
    ).toBeEnabled();
    await expect(gaps).toHaveCount(0);

    // The page's hint can trail the API's rules; the API's refusal names its
    // fields in the dialog.
    await page.route("**/api/orgs/request-opening-change", (route) =>
      route.fulfill({
        status: 422,
        contentType: "application/problem+json",
        body: JSON.stringify({
          type: "vetchium-problem-details/org-opening-incomplete",
          title: "Opening incomplete",
          status: 422,
          fields: ["content.work_arrangement", "recruiter_email"],
        }),
      }),
    );
    await confirmOpeningAction(page, "Publish");
    const refusal = page
      .getByRole("dialog")
      .getByRole("alert")
      .filter({ hasText: "This Opening is incomplete" });
    await expect(refusal).toBeVisible();
    for (const label of ["Work arrangement", "Recruiter"])
      await expect(
        refusal.getByRole("listitem").filter({ hasText: label }),
      ).toBeVisible();
  });
});

test.describe("in a British browser in India", () => {
  test.use({ locale: "en-GB", timezoneId: "Asia/Kolkata" });

  test("Opening times follow the browser's conventions and name its time zone", async ({
    page,
    request,
  }) => {
    await withOrg(request, async (org, api, owner) => {
      const created = await api.createOpening(owner, {
        content: { title: "Timed engineer" },
        team_member_emails: [],
      });
      expect(created.status(), await created.text()).toBe(201);
      await signIn(page, org);
      await page.goto(`${ORGS_PORTAL}/openings`);
      const moment = /\d{1,2} [A-Z][a-z]{2} \d{4}, \d{2}:\d{2} GMT\+5:30/;
      await expect(
        page
          .getByRole("row")
          .filter({ hasText: "Timed engineer" })
          .getByRole("cell", { name: moment }),
      ).toBeVisible();
      await page.goto(`${ORGS_PORTAL}/openings/1`);
      await expect(
        page.getByRole("listitem").filter({ hasText: moment }),
      ).toBeVisible();
    });
  });
});

test("the editor's steps show what each section needs, and a complete draft saves and publishes at once", async ({
  browser,
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/new`);
    await page.getByRole("textbox", { name: "Title" }).fill("Stepped engineer");
    const steps = editorSteps(page);
    await expect(
      steps.getByText("Missing: Description", { exact: false }),
    ).toBeVisible();
    await expect(
      steps.getByText("Missing: Hiring manager, Recruiter"),
    ).toBeVisible();
    const publish = page.getByRole("button", { name: "Save and publish" });
    await expect(publish).toBeDisabled();
    await expect(
      page.getByText(/^Complete \d+ more items to publish\.$/),
    ).toBeVisible();

    // One section shows at a time; Next and Back move between neighbours and
    // focus the section heading.
    await expect(page.getByText("Step 1 of 7")).toBeVisible();
    await expect(page.getByRole("button", { name: /^Back:/ })).toHaveCount(0);
    await page.getByRole("button", { name: "Next: Location" }).click();
    const locationHeading = page.getByRole("heading", {
      name: "Location",
      level: 3,
    });
    await expect(locationHeading).toBeFocused();
    await expect(page.getByText("Step 2 of 7")).toBeVisible();
    await expect(page.getByRole("textbox", { name: "Title" })).toBeHidden();
    await page.getByRole("button", { name: "Back: Basics" }).click();
    await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(
      "Stepped engineer",
    );

    // A step opens its section in view; the last one offers no Next.
    await steps.getByText("Hiring team and notes", { exact: true }).click();
    await expect(page.getByLabel("Hiring manager")).toBeInViewport();
    await steps.getByText("Pipeline", { exact: true }).click();
    await expect(page.getByText("Step 7 of 7")).toBeVisible();
    await expect(page.getByRole("button", { name: /^Next:/ })).toHaveCount(0);

    // Below lg the side panel stacks under the form, so a picker above the
    // section replaces its steps.
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(steps).toHaveCount(0);
    await expect(page.getByText("Step 7 of 7: Pipeline")).toBeVisible();
    await chooseOption(
      page,
      page.getByRole("combobox", { name: "Sections" }),
      "Step 6 of 7: Hiring team and notes",
    );
    await expect(page.getByLabel("Hiring manager")).toBeVisible();
    await page.getByRole("button", { name: "Back", exact: true }).click();
    await expect(
      page.getByRole("heading", { name: "Application questions", level: 3 }),
    ).toBeFocused();
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.getByRole("button", { name: "Create draft" }).click();
    await expect(page).toHaveURL(/\/openings\/1$/);

    const draft = (await (
      await api.getOpening(owner, { opening_number: 1 })
    ).json()) as OrgOpening;
    const saved = await api.saveOpeningWorkingCopy(owner, {
      opening_number: 1,
      version: draft.version,
      content: { ...completeContent, title: "Stepped engineer" },
    });
    expect(saved.status(), await saved.text()).toBe(200);
    const team = await api.setOpeningTeam(owner, {
      opening_number: 1,
      version: ((await saved.json()) as OrgOpening).version,
      hiring_manager_email: org.emailAddress,
      recruiter_email: org.emailAddress,
      team_member_emails: [],
    });
    expect(team.status(), await team.text()).toBe(200);

    await page.goto(`${ORGS_PORTAL}/openings/1/edit`);
    await expect(steps.getByText("Complete").first()).toBeVisible();
    await expect(steps.getByText(/^Missing:/)).toHaveCount(0);
    await page
      .getByRole("textbox", { name: "Title" })
      .fill("Published stepped engineer");
    await publish.click();
    await expect(page).toHaveURL(/\/openings\/1$/);
    await expect(page.getByText("Saved and published.")).toBeVisible();
    const read = await api.getOpening(owner, { opening_number: 1 });
    expect((await read.json()) as OrgOpening).toMatchObject({
      state: "published",
      live_content: { title: "Published stepped engineer" },
    });

    // Without approval rights the same action submits a request.
    const manager = await addOrgMember(
      api,
      owner,
      org.domain,
      `manager@${org.domain}`,
      ["org:manage_openings"],
    );
    const managerPage = await browser.newPage();
    try {
      await signIn(managerPage, manager);
      await managerPage.goto(`${ORGS_PORTAL}/openings/1/edit`);
      await managerPage
        .getByRole("textbox", { name: "Title" })
        .fill("Revised stepped engineer");
      await managerPage
        .getByRole("button", { name: "Save and submit changes for approval" })
        .click();
      await expect(managerPage).toHaveURL(/\/openings\/1$/);
      await expect(
        managerPage.getByText("Saved and submitted for approval."),
      ).toBeVisible();
      const pending = await api.getOpening(owner, { opening_number: 1 });
      expect((await pending.json()) as OrgOpening).toMatchObject({
        state: "published",
        live_content: { title: "Published stepped engineer" },
        working_content: { title: "Revised stepped engineer" },
        pending_request: { kind: "revise" },
      });
    } finally {
      await managerPage.close();
    }
  });
});

test("a suspended organization cannot open Opening pages", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org) => {
    await signIn(page, org);
    orgSQL(`UPDATE vetchium.orgs SET org_state='suspended', suspended_at=now()
      WHERE org_did=(SELECT org_did FROM vetchium.org_domains WHERE domain='${org.domain}')`);
    await page.goto(`${ORGS_PORTAL}/openings`);
    await expect(page).toHaveURL(`${ORGS_PORTAL}/restore-domain`);
  });
});

test("list exposes loading and retry states and remains usable by keyboard", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org) => {
    await signIn(page, org);
    let release: (() => void) | undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route("**/api/orgs/list-openings", async (route) => {
      await gate;
      await route.continue();
    });
    await page.goto(`${ORGS_PORTAL}/openings`);
    await expect(page.locator(".ant-spin-spinning")).toBeVisible();
    release?.();
    await expect(page.getByRole("table")).toBeVisible();
    await page.unroute("**/api/orgs/list-openings");
    await page.route("**/api/orgs/list-openings", async (route) => {
      await route.abort("failed");
    });
    await page.reload();
    await expect(
      page.getByText("This information could not be loaded."),
    ).toBeVisible();
    await page.unroute("**/api/orgs/list-openings");
    await page.getByRole("button", { name: "Try again" }).click();
    await expect(page.getByRole("table")).toBeVisible();
    await page
      .getByRole("searchbox", { name: "Search title" })
      .fill("Engineer");
    await page.getByRole("searchbox", { name: "Search title" }).press("Enter");
    await expect(page.getByRole("table")).toBeVisible();
  });
});

test("manager submits publication and approver finds and approves it", async ({
  browser,
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const manager = await addOrgMember(
      api,
      owner,
      org.domain,
      `manager@${org.domain}`,
      ["org:manage_openings"],
    );
    await createCompleteOpening(api, manager.token, manager.emailAddress);
    const managerPage = await browser.newPage();
    let releaseRequest = () => {};
    try {
      await signIn(managerPage, manager);
      await managerPage.goto(`${ORGS_PORTAL}/openings/1`);
      let markRequestStarted = () => {};
      const requestStarted = new Promise<void>((resolve) => {
        markRequestStarted = resolve;
      });
      const requestGate = new Promise<void>((release) => {
        releaseRequest = release;
      });
      await managerPage.route(
        "**/api/orgs/request-opening-change",
        async (route) => {
          markRequestStarted();
          await requestGate;
          await route.continue();
        },
      );
      await confirmOpeningAction(
        managerPage,
        "Submit for approval: Publish",
        "Ready for review",
      );
      await requestStarted;
      const actionDialog = managerPage.getByRole("dialog");
      await expect(
        actionDialog.getByRole("button", { name: "Cancel" }),
      ).toBeDisabled();
      await expect(
        actionDialog.getByRole("textbox", { name: "Note" }),
      ).toBeDisabled();
      releaseRequest();
      await expect(managerPage.getByText("Ready for review")).toBeVisible();
      await signIn(page, org);
      await page.goto(`${ORGS_PORTAL}/openings`);
      await expect(
        page
          .locator(".ant-statistic")
          .filter({ hasText: "Awaiting my approval" }),
      ).toContainText("1");
      await page.getByRole("button", { name: "Review requests" }).click();
      await expect(
        page.getByText(
          "Showing Openings with a request awaiting your approval.",
        ),
      ).toBeVisible();
      await expect(
        page.getByRole("row").filter({ hasText: "Opening engineer" }),
      ).toBeVisible();
      await page.goto(`${ORGS_PORTAL}/openings/1`);
      await expect(page.getByText(manager.emailAddress).first()).toBeVisible();
      await confirmOpeningAction(page, "Approve");
      await expect(
        page.getByText("Published", { exact: true }).first(),
      ).toBeVisible();
      await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(
        0,
      );
    } finally {
      releaseRequest();
      await managerPage.close();
    }
  });
});

test("rejection requires a note, then manager withdraws and resubmits", async ({
  browser,
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const manager = await addOrgMember(
      api,
      owner,
      org.domain,
      `manager@${org.domain}`,
      ["org:manage_openings"],
    );
    await createCompleteOpening(api, manager.token, manager.emailAddress);
    const managerPage = await browser.newPage();
    try {
      await signIn(managerPage, manager);
      await signIn(page, org);
      await managerPage.goto(`${ORGS_PORTAL}/openings/1`);
      await confirmOpeningAction(managerPage, "Submit for approval: Publish");
      await page.goto(`${ORGS_PORTAL}/openings/1`);
      await page.getByRole("button", { name: "Reject" }).click();
      const dialog = page.getByRole("dialog");
      await expect(
        dialog.getByRole("button", { name: "Confirm" }),
      ).toBeDisabled();
      await dialog
        .getByRole("textbox", { name: "Note" })
        .fill("Please add detail");
      await dialog.getByRole("button", { name: "Confirm" }).click();
      await expect(page.getByText("Please add detail")).toBeVisible();
      await managerPage.reload();
      await confirmOpeningAction(managerPage, "Submit for approval: Publish");
      await expect(
        managerPage.getByRole("button", { name: "Withdraw request" }),
      ).toBeVisible();
      await managerPage
        .getByRole("button", { name: "Withdraw request" })
        .click();
      await expect(
        managerPage.getByRole("button", {
          name: "Submit for approval: Publish",
        }),
      ).toBeVisible();
      await confirmOpeningAction(managerPage, "Submit for approval: Publish");
      await expect(
        managerPage.getByRole("button", { name: "Withdraw request" }),
      ).toBeVisible();
    } finally {
      await managerPage.close();
    }
  });
});

test("approver directly publishes, revises, pauses, reopens, and closes over a pending request", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    await createCompleteOpening(api, owner, org.emailAddress);
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/1`);
    await confirmOpeningAction(page, "Publish");
    await expect(
      page.getByText("Published", { exact: true }).first(),
    ).toBeVisible();
    await page.getByRole("button", { name: "Edit", exact: true }).click();
    await page.getByRole("textbox", { name: "Title" }).fill("Revised engineer");
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page.getByText("Revised engineer").first()).toBeVisible();
    await confirmOpeningAction(page, "Publish revision");
    await expect(page.getByText("Revised engineer").first()).toBeVisible();
    await confirmOpeningAction(page, "Pause");
    await expect(
      page.getByText("Paused", { exact: true }).first(),
    ).toBeVisible();
    await confirmOpeningAction(page, "Reopen");
    await expect(
      page.getByText("Published", { exact: true }).first(),
    ).toBeVisible();
    const read = await api.getOpening(owner, { opening_number: 1 });
    const current = (await read.json()) as OrgOpening;
    const manager = await addOrgMember(
      api,
      owner,
      org.domain,
      `manager@${org.domain}`,
      ["org:manage_openings"],
    );
    const pending = await api.requestOpeningChange(manager.token, {
      opening_number: 1,
      version: current.version,
      kind: "pause",
    });
    expect(pending.status(), await pending.text()).toBe(200);
    await page.reload();
    await expect(page.getByText("Pending request").first()).toBeVisible();
    await confirmOpeningAction(page, "Close");
    await expect(
      page.getByText("Closed", { exact: true }).first(),
    ).toBeVisible();
    await expect(page.getByText("Superseded")).toBeVisible();
  });
});

test("revision review shows live and working copies and reports a version conflict", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const created = await createCompleteOpening(api, owner, org.emailAddress);
    const publishedResponse = await api.requestOpeningChange(owner, {
      opening_number: 1,
      version: created.version,
      kind: "publish",
    });
    const published = (await publishedResponse.json()) as OrgOpening;
    const savedResponse = await api.saveOpeningWorkingCopy(owner, {
      opening_number: 1,
      version: published.version,
      content: { ...published.live_content, title: "New revision" },
    });
    const saved = (await savedResponse.json()) as OrgOpening;
    const manager = await addOrgMember(
      api,
      owner,
      org.domain,
      `manager@${org.domain}`,
      ["org:manage_openings"],
    );
    const requested = await api.requestOpeningChange(manager.token, {
      opening_number: 1,
      version: saved.version,
      kind: "revise",
      note: "Review this change",
    });
    expect(requested.status(), await requested.text()).toBe(200);
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/1`);
    await expect(page.getByText("Live content", { exact: true })).toBeVisible();
    await expect(page.getByText("Working copy", { exact: true })).toBeVisible();
    await expect(
      page.getByText("Review this change", { exact: true }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Approve" }).click();
    const read = await api.getOpening(owner, { opening_number: 1 });
    const current = (await read.json()) as OrgOpening;
    const changed = await api.setOpeningTeam(owner, {
      opening_number: 1,
      version: current.version,
      team_member_emails: [],
      internal_notes: "New internal note",
    });
    expect(changed.status(), await changed.text()).toBe(200);
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Confirm" })
      .click();
    await expect(page.getByText(/This Opening changed/).first()).toBeVisible();
  });
});

test("manager requests pause, reopen, and close and approver confirms each effect", async ({
  browser,
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const created = await createCompleteOpening(api, owner, org.emailAddress);
    const published = await api.requestOpeningChange(owner, {
      opening_number: 1,
      version: created.version,
      kind: "publish",
    });
    expect(published.status(), await published.text()).toBe(200);
    const manager = await addOrgMember(
      api,
      owner,
      org.domain,
      `manager@${org.domain}`,
      ["org:manage_openings"],
    );
    const managerPage = await browser.newPage();
    try {
      await signIn(managerPage, manager);
      await signIn(page, org);
      for (const [kind, effect, state] of [
        ["pause", "Pause", "Paused"],
        ["reopen", "Reopen", "Published"],
        ["close", "Close", "Closed"],
      ] as const) {
        await managerPage.goto(`${ORGS_PORTAL}/openings/1`);
        await confirmOpeningAction(
          managerPage,
          `Submit for approval: ${effect}`,
        );
        await page.goto(`${ORGS_PORTAL}/openings/1`);
        await page.getByRole("button", { name: "Approve" }).click();
        if (kind === "pause" || kind === "close") {
          await expect(
            page.getByRole("dialog").getByRole("alert"),
          ).toBeVisible();
        }
        await page
          .getByRole("dialog")
          .getByRole("button", { name: "Confirm" })
          .click();
        await expect(
          page.getByText(state, { exact: true }).first(),
        ).toBeVisible();
      }
    } finally {
      await managerPage.close();
    }
  });
});

test("managers edit application questions within their bounds and see the published-questions warning", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const created = await api.createOpening(owner, {
      content: {
        ...completeContent,
        questions: [
          {
            text: "Notice period in days?",
            type: "number",
            required: true,
            min: 0,
            max: 90,
          },
        ],
      },
      hiring_manager_email: org.emailAddress,
      recruiter_email: org.emailAddress,
      team_member_emails: [],
    });
    expect(created.status(), await created.text()).toBe(201);
    const draft = (await created.json()) as OrgOpening;
    const published = await api.requestOpeningChange(owner, {
      opening_number: 1,
      version: draft.version,
      kind: "publish",
    });
    expect(published.status(), await published.text()).toBe(200);
    const liveID = ((await published.json()) as OrgOpening).live_content
      ?.questions?.[0]?.id;
    expect(liveID).toBeDefined();

    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/1/edit`);
    await openEditorStep(page, "Application questions");
    // Saved questions start closed to one summary line each.
    const firstQuestion = page.getByRole("button", {
      name: /1\. Notice period in days\?/,
    });
    await expect(firstQuestion).toContainText(
      "Whole number · Required · 0 to 90",
    );
    const questionText = page.getByRole("textbox", {
      name: "Question",
      exact: true,
    });
    await expect(questionText).toHaveCount(0);
    await firstQuestion.click();
    await expect(questionText).toHaveValue("Notice period in days?");

    // The preview shows the Hub page and the form applicants fill in.
    await page.getByRole("tab", { name: "Candidate preview" }).click();
    await expect(
      page.getByRole("button", { name: "Apply", exact: true }),
    ).toBeDisabled();
    await page.getByText("Application form", { exact: true }).click();
    await expect(
      page.getByRole("spinbutton", { name: /Notice period in days\?/ }),
    ).toBeVisible();
    await page.getByRole("tab", { name: "Edit" }).click();
    const warning = page.getByText(
      "These questions differ from the published ones",
    );
    await expect(warning).toHaveCount(0);

    const largest = page.getByRole("spinbutton", { name: "Largest answer" });
    await expect(largest).toHaveAttribute("aria-valuemax", "1000000000");
    await page.getByRole("spinbutton", { name: "Smallest answer" }).fill("100");
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(
      page.getByText("Must be at least the smallest answer."),
    ).toBeVisible();
    // Back to the published values, so there is nothing to warn about.
    await page.getByRole("spinbutton", { name: "Smallest answer" }).fill("0");
    await expect(warning).toHaveCount(0);

    await page.getByRole("button", { name: "Add question" }).click();
    await expect(warning).toBeVisible();
    await questionText.nth(1).fill("Where would you work?");
    await chooseOption(
      page,
      page.getByRole("combobox", { name: "Answer type" }).nth(1),
      "One choice",
    );
    await page.getByRole("textbox", { name: "Option 1" }).fill("Remote");
    await page.getByRole("textbox", { name: "Option 2" }).fill("remote");
    const addOption = page.getByRole("button", { name: "Add option" });
    for (let count = 2; count < 8; count += 1) await addOption.click();
    await expect(addOption).toBeDisabled();
    await expect(
      page.getByText("A question has at most 8 options."),
    ).toBeVisible();
    for (let count = 8; count > 2; count -= 1)
      await page
        .getByRole("button", { name: `Remove option ${count}` })
        .click();
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(
      page.getByText("Each option must be different.").first(),
    ).toBeVisible();
    await page.getByRole("textbox", { name: "Option 2" }).fill("Office");

    const addQuestion = page.getByRole("button", { name: "Add question" });
    for (let count = 2; count < 10; count += 1) await addQuestion.click();
    await expect(addQuestion).toBeDisabled();
    await expect(
      page.getByText("An Opening asks at most 10 questions."),
    ).toBeVisible();
    for (let count = 10; count > 3; count -= 1)
      await page
        .getByRole("button", { name: `Remove question ${count}` })
        .click();
    // Each type shows only its own inputs; options left from a choice type
    // are not sent.
    await questionText.nth(2).fill("Can you travel?");
    const thirdType = page
      .getByRole("combobox", { name: "Answer type" })
      .nth(2);
    const optionInputs = page.getByRole("textbox", { name: "Option 1" });
    for (const type of ["Long text", "Several choices"]) {
      await chooseOption(page, thirdType, type);
    }
    await expect(optionInputs).toHaveCount(2);
    await chooseOption(page, thirdType, "Whole number");
    await expect(optionInputs).toHaveCount(1);
    await expect(
      page.getByRole("spinbutton", { name: "Smallest answer" }),
    ).toHaveCount(2);
    await chooseOption(page, thirdType, "Yes or no");
    await expect(
      page.getByRole("spinbutton", { name: "Smallest answer" }),
    ).toHaveCount(1);
    await page.getByRole("button", { name: "Move question 2 up" }).click();
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page).toHaveURL(/\/openings\/1$/);

    const read = await api.getOpening(owner, { opening_number: 1 });
    const opening = (await read.json()) as OrgOpening;
    expect(opening.working_content?.questions).toEqual([
      {
        id: expect.any(String),
        text: "Where would you work?",
        type: "single_choice",
        required: false,
        options: ["Remote", "Office"],
      },
      {
        id: liveID,
        text: "Notice period in days?",
        type: "number",
        required: true,
        min: 0,
        max: 90,
      },
      {
        id: expect.any(String),
        text: "Can you travel?",
        type: "yes_no",
        required: false,
      },
    ]);
    await expect(
      page.getByText("One choice · Optional · Options: Remote, Office"),
    ).toBeVisible();
    await expect(
      page.getByText("Whole number · Required · 0 to 90").first(),
    ).toBeVisible();
  });
});

test("tags are picked by default and German name, shown on detail and preview, capped at five, and cleared", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    await createCompleteOpening(api, owner, org.emailAddress);
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/1/edit`);
    await chooseOption(
      page,
      page.getByRole("combobox", { name: "Select language" }),
      "Deutsch (Deutschland)",
    );
    await expect(page.locator("html")).toHaveAttribute("lang", "de-DE");
    await openEditorStep(page, "Stelle und Anforderungen", "Abschnitte");

    const dropdown = page.locator(".ant-select-dropdown:visible");
    const tags = page.getByRole("combobox", { name: "Schlagwörter" });
    const pick = async (search: string, name: string) => {
      await tags.fill(search);
      await dropdown.getByTitle(name, { exact: true }).click();
    };
    await pick("Künstliche", "Künstliche Intelligenz");
    await pick("Pyth", "Python");

    await page.getByRole("tab", { name: "Vorschau für Bewerbende" }).click();
    const previewTags = page
      .getByRole("tabpanel")
      .getByRole("list", { name: "Schlagwörter" });
    await expect(previewTags.getByRole("listitem")).toHaveText([
      "Künstliche Intelligenz",
      "Python",
    ]);
    await page.getByRole("tab", { name: "Bearbeiten" }).click();
    await page.getByRole("button", { name: "Speichern", exact: true }).click();
    await expect(page).toHaveURL(/\/openings\/1$/);
    await expect(
      page.getByRole("list", { name: "Schlagwörter" }).getByRole("listitem"),
    ).toHaveText(["Künstliche Intelligenz", "Python"]);
    const saved = await api.getOpening(owner, { opening_number: 1 });
    expect(((await saved.json()) as OrgOpening).working_content?.tags).toEqual([
      "artificial-intelligence",
      "python",
    ]);

    await page.goto(`${ORGS_PORTAL}/openings/1/edit`);
    await openEditorStep(page, "Stelle und Anforderungen", "Abschnitte");
    for (const name of ["Rust", "Kotlin", "Swift"]) await pick(name, name);
    // Five are picked, so every other tag is offered but cannot be chosen.
    await expect(
      dropdown.getByTitle("Buchhaltung", { exact: true }),
    ).toHaveClass(/ant-select-item-option-disabled/);
    for (let index = 0; index < 5; index++) await tags.press("Backspace");
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "Speichern", exact: true }).click();
    await expect(page).toHaveURL(/\/openings\/1$/);
    await expect(page.getByRole("list", { name: "Schlagwörter" })).toHaveCount(
      0,
    );
    const cleared = await api.getOpening(owner, { opening_number: 1 });
    expect((await cleared.json()) as OrgOpening).not.toHaveProperty(
      "working_content.tags",
    );
  });
});

test("the working-copy switch names Tags after a tag-only revision", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const draft = await createCompleteOpening(api, owner, org.emailAddress);
    const published = await api.requestOpeningChange(owner, {
      opening_number: draft.opening_number,
      version: draft.version,
      kind: "publish",
    });
    expect(published.status(), await published.text()).toBe(200);
    const live = (await published.json()) as OrgOpening;
    const revised = await api.saveOpeningWorkingCopy(owner, {
      opening_number: live.opening_number,
      version: live.version,
      content: { ...completeContent, tags: ["golang"] },
    });
    expect(revised.status(), await revised.text()).toBe(200);

    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings/1`);
    await expect(
      page.getByText("Changed in the working copy: Tags", { exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("list", { name: "Tags" }).getByRole("listitem"),
    ).toHaveText(["Go"]);
  });
});

test("the Openings list filters by tag and keeps it across a reload", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    for (const [title, tags] of [
      ["Tagged role", ["golang"]],
      ["Plain role", undefined],
    ] as const) {
      const response = await api.createOpening(owner, {
        content: tags === undefined ? { title } : { title, tags: [...tags] },
        team_member_emails: [],
      });
      expect(response.status(), await response.text()).toBe(201);
    }
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings`);
    await expect(page.getByRole("link", { name: "Plain role" })).toBeVisible();
    await page.getByRole("button", { name: "More filters" }).click();
    await page.getByRole("combobox", { name: "Tag", exact: true }).fill("go");
    await page
      .locator(".ant-select-dropdown:visible")
      .getByTitle("Go", { exact: true })
      .click();
    await expect(page).toHaveURL(/[?&]tag=golang/);
    await expect(page.getByRole("link", { name: "Tagged role" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Plain role" })).toHaveCount(0);

    await page.reload();
    await expect(page.getByRole("link", { name: "Tagged role" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Plain role" })).toHaveCount(0);
    await expect(
      page.getByRole("combobox", { name: "Tag", exact: true }),
    ).toBeVisible();
  });
});

test("a failed tag catalog read is shown in the Tag filter and the Tags field", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const response = await api.createOpening(owner, {
      content: { ...completeContent, title: "Tagged role", tags: ["golang"] },
      hiring_manager_email: org.emailAddress,
      recruiter_email: org.emailAddress,
      team_member_emails: [],
    });
    expect(response.status(), await response.text()).toBe(201);
    await page.route("**/api/orgs/list-opening-tags", (route) =>
      route.fulfill({
        status: 500,
        contentType: "application/problem+json",
        body: JSON.stringify(InternalServerError),
      }),
    );
    await signIn(page, org);
    await page.goto(`${ORGS_PORTAL}/openings`);
    await expect(page.getByRole("link", { name: "Tagged role" })).toBeVisible();
    await page.getByRole("button", { name: "More filters" }).click();
    await expect(page.getByText("Tags could not be loaded")).toBeVisible();

    await page.goto(`${ORGS_PORTAL}/openings/1/edit`);
    await openEditorStep(page, "Role and requirements");
    // Without the catalog a tag shows as its OID (OPN-TAG-004).
    await expect(page.getByTitle("golang", { exact: true })).toBeVisible();
    await page.getByRole("combobox", { name: "Tags" }).click();
    await expect(
      page.locator(".ant-select-dropdown:visible").getByRole("alert"),
    ).toHaveText("Tags could not be loaded");
  });
});
