import type { ApplicationDetail } from "typespec/orgs/applications/applications";
import { expect, test } from "../lib/admin-fixtures.ts";
import { seedApplication } from "../lib/hiring-seed.ts";
import { expectContinuousNavigationEdge } from "../lib/navigation-edge.ts";
import { addOrgMember, inviteeAddress, orgSQL } from "../lib/orgs-api.ts";
import {
  detailOf,
  orgDIDSQL,
  publishedOpening,
  stageOf,
} from "../lib/orgs-applications.ts";
import {
  agencyRequestState,
  personAsks,
  withAgency,
} from "../lib/orgs-chat-requests.ts";
import {
  accountMenu,
  openAccountPage,
  sidebarPage,
  signIn,
  signOut,
  withOrg,
} from "../lib/orgs-ui.ts";
import { ORGS_PORTAL } from "../lib/portals.ts";

test.describe.configure({ timeout: 180_000 });

test("Home shows the interviews waiting on the person and stays pinned in the sidebar", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner, world) => {
    const { opening, stages } = await publishedOpening(api, owner, org, {
      title: "Platform engineer",
    });
    const n = opening.opening_number;
    const panel = stageOf(stages, 1);
    const schedule = async (name: string): Promise<number> => {
      const { number } = await seedApplication(world, n, {
        name,
        state: "in_pipeline",
        stageId: panel.id,
      });
      const before: ApplicationDetail = await detailOf(api, owner, n, number);
      const response = await api.scheduleInterview(owner, {
        opening_number: n,
        application_number: number,
        version: before.version,
        start_time: new Date(Date.now() + 2 * 3_600_000).toISOString(),
        duration_minutes: 45,
        mode: "video",
        video_url: "https://meet.example.com/room",
        interviewer_emails: [org.emailAddress],
      });
      expect(response.status(), await response.text()).toBe(200);
      return number;
    };
    await schedule("Ada Lovelace");
    const held = await schedule("Grace Hopper");
    // As if Grace's interview had been held and marked completed.
    orgSQL(
      `UPDATE vetchium.org_interviews AS i
       SET starts_at = now() - interval '2 hours',
           interview_state = 'completed', ended_at = now()
       FROM vetchium.org_applications AS a
       JOIN vetchium.org_openings AS o USING (org_opening_id)
       WHERE a.org_application_id = i.org_application_id
         AND o.org_did = ${orgDIDSQL(org.domain)}
         AND o.opening_number = ${n}
         AND a.application_number = ${held}`,
    );

    await signIn(page, org);
    await expect(page).toHaveURL(`${ORGS_PORTAL}/`);
    await expect(
      page.getByRole("heading", { name: "Home", level: 1 }),
    ).toBeVisible();
    await expect(page.getByTestId("home-upcoming-count")).toContainText("1");
    // An Org without the sourcing Capability has no chat requests to show.
    await expect(page.getByTestId("home-chat-requests")).toHaveCount(0);
    await expect(page.getByTestId("home-feedback-due-count")).toContainText(
      "1",
    );
    const upcoming = page.getByTestId("home-upcoming");
    await expect(
      upcoming.getByRole("link", { name: "Ada Lovelace" }),
    ).toBeVisible();
    await expect(upcoming.getByText("Grace Hopper")).toHaveCount(0);
    const due = page.getByTestId("home-feedback-due");
    await expect(due.getByRole("link", { name: "Grace Hopper" })).toBeVisible();
    await expect(due.getByText("Due", { exact: true })).toBeVisible();
    // The owner runs the Opening and approves its own requests at once.
    await expect(
      page
        .getByTestId("home-openings")
        .getByRole("link", { name: "Platform engineer" }),
    ).toBeVisible();
    await expect(page.getByTestId("home-approvals")).toContainText(
      "No Opening requests are waiting for you.",
    );
    // No account details, and no marketplace cards for an Org with none.
    await expect(page.getByText("Signed in as")).toHaveCount(0);
    await expect(page.getByTestId("home-jobs")).toHaveCount(0);
    await expect(page.getByTestId("home-work")).toHaveCount(0);
    await expect(page.getByTestId("home-client-requests")).toHaveCount(0);
    await expect(page.getByTestId("home-seats-alert")).toHaveCount(0);

    // Home and My interviews stay in the sidebar from any workspace page.
    await sidebarPage(page, "Openings").click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/openings`);
    await sidebarPage(page, "Home").click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/`);
    await sidebarPage(page, "Openings").click();
    await sidebarPage(page, "My interviews").click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/my-interviews`);
    await expect(sidebarPage(page, "Openings")).toBeVisible();
    // The account menu keeps only the account.
    await accountMenu(page).click();
    const dropdown = page
      .getByRole("menu")
      .filter({ has: page.getByRole("menuitem", { name: /Sign out/ }) });
    await expect(
      dropdown.getByRole("menuitem", { name: /My account/ }),
    ).toBeVisible();
    await expect(dropdown.getByRole("menuitem", { name: /Home/ })).toHaveCount(
      0,
    );
    await page.keyboard.press("Escape");
    await openAccountPage(page, "My account");
    await expect(page).toHaveURL(`${ORGS_PORTAL}/account`);
  });
});

test("My interviews opens on Upcoming and keeps its tab in the URL", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner, world) => {
    const { opening, stages } = await publishedOpening(api, owner, org);
    const n = opening.opening_number;
    const { number } = await seedApplication(world, n, {
      name: "Alan Turing",
      state: "in_pipeline",
      stageId: stageOf(stages, 1).id,
    });
    const scheduled = await api.scheduleInterview(owner, {
      opening_number: n,
      application_number: number,
      version: (await detailOf(api, owner, n, number)).version,
      start_time: new Date(Date.now() + 3_600_000).toISOString(),
      duration_minutes: 30,
      mode: "video",
      video_url: "https://meet.example.com/room",
      interviewer_emails: [org.emailAddress],
    });
    expect(scheduled.status(), await scheduled.text()).toBe(200);
    // Over but not recorded: the interviewer still owes the outcome.
    orgSQL(
      `UPDATE vetchium.org_interviews AS i
       SET starts_at = now() - interval '2 hours'
       FROM vetchium.org_applications AS a
       JOIN vetchium.org_openings AS o USING (org_opening_id)
       WHERE a.org_application_id = i.org_application_id
         AND o.org_did = ${orgDIDSQL(org.domain)}
         AND o.opening_number = ${n}
         AND a.application_number = ${number}`,
    );

    await signIn(page, org);
    await expect(
      page.getByTestId("home-feedback-due").getByText("Record the outcome"),
    ).toBeVisible();
    await page
      .getByTestId("home-feedback-due")
      .getByRole("link", { name: "See all" })
      .click();
    await expect(page).toHaveURL(
      `${ORGS_PORTAL}/my-interviews?tab=feedback_due`,
    );
    const feedbackTab = page.getByRole("tab", { name: "Feedback due (1)" });
    await expect(feedbackTab).toHaveAttribute("aria-selected", "true");
    await expect(page.getByRole("link", { name: "Alan Turing" })).toBeVisible();
    await expect(
      page.getByRole("cell", { name: "Record the outcome" }),
    ).toBeVisible();

    await page.getByRole("tab", { name: "Upcoming (0)" }).click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/my-interviews`);
    await expect(page.getByText("No interviews are coming up.")).toBeVisible();

    await page.getByRole("tab", { name: "All", exact: true }).click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/my-interviews?tab=all`);
    await page.reload();
    await expect(
      page.getByRole("tab", { name: "All", exact: true }),
    ).toHaveAttribute("aria-selected", "true");
    await expect(page.getByRole("link", { name: "Alan Turing" })).toBeVisible();
  });
});

test("Home warns billing managers as seats run out", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    // Free holds 5 seats; the owner and three invitations use 80 percent.
    const invited = await api.inviteUsers(owner, {
      email_addresses: Array.from({ length: 3 }, () =>
        inviteeAddress(org.domain),
      ),
    });
    expect(invited.status(), await invited.text()).toBe(200);
    await signIn(page, org);
    const alert = page.getByTestId("home-seats-alert");
    await expect(alert).toContainText("4 of 5 seats are in use.");

    const last = await api.inviteUsers(owner, {
      email_addresses: [inviteeAddress(org.domain)],
    });
    expect(last.status(), await last.text()).toBe(200);
    await page.reload();
    await expect(alert).toContainText("All 5 seats are in use");
    await alert.getByRole("link", { name: "See plans" }).click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/plans`);
  });
});

test("Home guides a new Org through its first steps until they are done", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    await signIn(page, org);
    const setup = page.getByTestId("home-setup");
    await expect(setup.getByTestId("setup-plan")).toContainText(
      "Free plan: 5 users and 25 job openings a year.",
    );
    await setup.getByRole("button", { name: "See plans" }).click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/plans`);
    await sidebarPage(page, "Home").click();
    await setup.getByRole("button", { name: "Invite people" }).click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/members`);
    await sidebarPage(page, "Home").click();
    await setup.getByRole("button", { name: "Create Opening" }).click();
    await expect(page).toHaveURL(`${ORGS_PORTAL}/openings/new`);

    await publishedOpening(api, owner, org, { title: "First job" });
    await page.goto(`${ORGS_PORTAL}/`);
    const opening = setup.getByTestId("setup-opening");
    await expect(opening).toContainText("Done");
    await expect(opening.getByRole("button")).toHaveCount(0);

    const invited = await api.inviteUsers(owner, {
      email_addresses: [inviteeAddress(org.domain)],
    });
    expect(invited.status(), await invited.text()).toBe(200);
    await page.reload();
    await expect(page.getByTestId("home-upcoming-count")).toBeVisible();
    await expect(setup).toHaveCount(0);
  });
});

test("Home shows each person only the setup steps they may do, and hides them for good", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org, api, owner) => {
    const recruiter = await addOrgMember(
      api,
      owner,
      org.domain,
      inviteeAddress(org.domain, "recruiter"),
      ["org:manage_openings"],
    );
    const viewer = await addOrgMember(
      api,
      owner,
      org.domain,
      inviteeAddress(org.domain, "viewer"),
    );
    const setup = page.getByTestId("home-setup");

    await signIn(page, viewer);
    await expect(page.getByTestId("home-upcoming-count")).toBeVisible();
    await expect(setup).toHaveCount(0);
    await signOut(page);

    await signIn(page, recruiter);
    await expect(setup.getByTestId("setup-opening")).toBeVisible();
    await expect(setup.getByTestId("setup-people")).toHaveCount(0);
    await expect(setup.getByTestId("setup-plan")).toHaveCount(0);

    // A failed save keeps the card and says so.
    await page.route("**/api/orgs/dismiss-home-setup", (route) =>
      route.abort(),
    );
    await setup.getByRole("button", { name: "Hide" }).click();
    await expect(setup.getByRole("alert")).toBeVisible();
    await page.unroute("**/api/orgs/dismiss-home-setup");

    await setup.getByRole("button", { name: "Hide" }).click();
    await expect(setup).toHaveCount(0);
    await page.reload();
    await expect(page.getByTestId("home-upcoming-count")).toBeVisible();
    await expect(setup).toHaveCount(0);
    await signOut(page);

    // The owner did not hide it.
    await signIn(page, org);
    await expect(setup).toBeVisible();
  });
});

test("Home shows an agent the chat requests waiting for the agency, and not a colleague without fulfil_engagements", async ({
  page,
  request,
}) => {
  await withAgency(request, async (agency) => {
    const { provider } = agency.pair;
    const [opening] = agency.openings;
    for (const name of ["Ana Early", "Ben Later"]) {
      const person = agency.person("sgp", name);
      const asked = await personAsks(agency, person, opening);
      await agencyRequestState(
        agency,
        "to_agency",
        {
          hub_user_handle: person.handle,
          request_number: asked.request_number,
        },
        "pending",
      );
    }
    const colleague = await addOrgMember(
      provider.api,
      provider.owner,
      provider.org.domain,
      inviteeAddress(provider.org.domain, "viewer"),
    );

    await signIn(page, provider.org);
    const card = page.getByTestId("home-chat-requests");
    await expect(card).toContainText("Chat requests (2)");
    await expect(card.getByText("Ana Early")).toBeVisible();
    await expect(card.getByText("Ben Later")).toBeVisible();
    await card.getByRole("link", { name: "See all" }).click();
    await expect(page).toHaveURL(
      /\/sourcing\/contacts\?tab=requests_received$/,
    );
    await expect(
      page.getByRole("tab", { name: "To answer (2)", selected: true }),
    ).toBeVisible();
    await expect(page.getByRole("row", { name: /Ana Early/ })).toContainText(
      "Request received",
    );

    await signOut(page);
    await signIn(page, colleague);
    await expect(
      page.getByRole("heading", { name: "Home", level: 1 }),
    ).toBeVisible();
    await expect(page.getByTestId("home-chat-requests")).toHaveCount(0);
  });
});

test("the sidebar's border runs its full height, past the switcher and divider", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org) => {
    await signIn(page, org);
    await expect(
      page.getByRole("combobox", { name: "Workspace" }),
    ).toBeVisible();
    await expectContinuousNavigationEdge(page);
  });
});

test("the sidebar folds to icons, hides the workspace switcher, and unfolds again", async ({
  page,
  request,
}) => {
  await withOrg(request, async (org) => {
    await signIn(page, org);
    const sidebar = page.getByRole("complementary");
    const toggle = page.getByRole("button", { name: "Navigation" });
    const switcher = sidebar.getByRole("combobox", { name: "Workspace" });
    await expect(switcher).toBeVisible();
    await expect(toggle).toHaveAttribute("aria-expanded", "true");

    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await expect(switcher).toBeHidden();
    await expect(sidebar.getByRole("menuitem")).not.toHaveCount(0);

    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-expanded", "true");
    await expect(switcher).toBeVisible();
  });
});
