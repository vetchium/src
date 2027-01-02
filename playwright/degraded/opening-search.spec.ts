import { randomUUID } from "node:crypto";
import { startService, stopService } from "../lib/ci-stack.ts";
import { loginOrg, OrgsAPI } from "../lib/orgs-api.ts";
import { publishedOpening } from "../lib/orgs-applications.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import { expect, type OrgTestOrg, test } from "../lib/region-ui.ts";

// The other tenants reach usa1 through this service.
const REMOTE_MESH = "mesh-api-usa1";

// The CI stack's browser container, as in the chromium project.
test.use({
  connectOptions: {
    wsEndpoint:
      process.env.PLAYWRIGHT_BROWSER_ENDPOINT ?? "ws://127.0.0.1:18030/",
    exposeNetwork: "<loopback>",
  },
});

let stopped = false;

test.afterEach(async () => {
  if (stopped) await startService(REMOTE_MESH);
  stopped = false;
});

test("with one tenant stopped, the search names its location, and Try again finds its Openings after it returns", async ({
  hubUser,
  org,
  page,
  request,
}) => {
  const word = `t${randomUUID().replaceAll("-", "").slice(0, 12)}`;
  async function publish(owner: OrgTestOrg, title: string) {
    const api = new OrgsAPI(request, owner.tenant);
    await publishedOpening(api, await loginOrg(api, owner), owner, { title });
  }
  await publish(await org("sgp"), `${word} Nearby`);
  await publish(await org("usa1"), `${word} Faraway`);
  const user = await hubUser("sgp");
  await page.goto(`${HUB_PORTAL}/login`);
  await page.getByLabel("Email address").fill(user.email);
  await page.getByLabel("Password", { exact: true }).fill(user.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(
    page.getByRole("heading", { name: /^(Welcome|Hello), / }),
  ).toBeVisible();

  const nearby = page.getByRole("link", {
    name: `${word} Nearby (opens in a new tab)`,
    exact: true,
  });
  const faraway = page.getByRole("link", {
    name: `${word} Faraway (opens in a new tab)`,
    exact: true,
  });
  await page.goto(`${HUB_PORTAL}/openings?q=${word}`);
  await expect(nearby).toBeVisible();
  await expect(faraway).toBeVisible();

  stopService(REMOTE_MESH);
  stopped = true;
  await page.reload();
  const notice = page.getByRole("alert");
  await expect(notice).toContainText("No answer from US East");
  await expect(notice).toContainText(
    "Openings in other countries can be missing too.",
  );
  await expect(notice).not.toContainText("usa1");
  await expect(nearby).toBeVisible();
  await expect(faraway).toHaveCount(0);

  await startService(REMOTE_MESH);
  stopped = false;
  // The tenant is paused; only a retry asks it at once.
  await notice.getByRole("button", { name: "Try again" }).click();
  await expect(faraway).toBeVisible();
  await expect(notice).toHaveCount(0);
});
