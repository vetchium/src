import { expect, test } from "../lib/admin-fixtures.ts";
import { ciLoopbackPort } from "../lib/ci-stack.ts";
import { HubAPI } from "../lib/hub-api.ts";

// VictoriaMetrics scrapes every Go service and Traefik in the CI stack; these
// tests read it directly, outside the API contract and its coverage.
const victoriaMetrics = `http://127.0.0.1:${ciLoopbackPort("victoriametrics", 8428)}`;

const expectedJobs = [
  "admin-api",
  "edge",
  "global-coordinator",
  "hub-api",
  "mcp-server",
  "mesh-api",
  "orgs-api",
  "traefik",
  "workers",
];

interface ScrapeTarget {
  health: string;
  labels: { job: string };
}

async function scrapeTargets(): Promise<ScrapeTarget[]> {
  const response = await fetch(`${victoriaMetrics}/api/v1/targets`);
  expect(response.status).toBe(200);
  const body = (await response.json()) as {
    data: { activeTargets: ScrapeTarget[] };
  };
  return body.data.activeTargets;
}

async function instantValue(query: string): Promise<number> {
  const url = new URL(`${victoriaMetrics}/api/v1/query`);
  url.searchParams.set("query", query);
  const response = await fetch(url);
  expect(response.status).toBe(200);
  const body = (await response.json()) as {
    data: { result: { value: [number, string] }[] };
  };
  return body.data.result.reduce((sum, row) => sum + Number(row.value[1]), 0);
}

test("every metrics scrape target is up", async () => {
  await expect
    .poll(
      async () => {
        const targets = await scrapeTargets();
        return {
          jobs: [...new Set(targets.map((t) => t.labels.job))].sort(),
          down: targets.filter((t) => t.health !== "up").length,
        };
      },
      { timeout: 25_000, intervals: [1_000] },
    )
    .toEqual({ jobs: expectedJobs, down: 0 });
});

test("a Hub API response is counted by route, status, and tenant", async ({
  request,
}) => {
  const query =
    'sum(http_server_request_duration_seconds_count{job="hub-api",' +
    'tenant="usa1",route="GET /api/hub/my-info",code="401"})';
  const before = await instantValue(query);
  const response = await new HubAPI(request, "usa1").myInfo(
    "not-a-session-token",
  );
  expect(response.status()).toBe(401);
  await expect
    .poll(() => instantValue(query), { timeout: 25_000, intervals: [1_000] })
    .toBeGreaterThan(before);
});

test("Hub API database statements are timed by sqlc query name", async () => {
  await expect
    .poll(
      () =>
        instantValue(
          'count(db_client_query_duration_seconds_count{job="hub-api",' +
            'query!~"other|begin|commit|rollback"})',
        ),
      { timeout: 25_000, intervals: [1_000] },
    )
    .toBeGreaterThan(0);
});
