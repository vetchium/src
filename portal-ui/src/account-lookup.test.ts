import assert from "node:assert/strict";
import { test } from "node:test";
import {
  AccountDirectoryUnavailableError,
  chosenTenant,
  findAccountTenant,
  homeTenant,
} from "./account-lookup.ts";
import { APIError } from "./api.ts";
import type { PortalRegion, RegionTable } from "./regions.ts";

function region(tenantId: string, location: string): PortalRegion {
  return {
    tenantId,
    location,
    hostingCountry: "SG",
    apiOrigin: `https://${tenantId}.example.test`,
    hubSignupEnabled: true,
    orgSignupEnabled: true,
  };
}

const table: RegionTable = {
  defaultTenant: "bbb",
  tenants: [
    region("aaa", "east"),
    region("bbb", "west"),
    region("ccc", "north"),
  ],
  countries: [
    { country: "IN", tenants: ["ccc"] },
    { country: "CA", tenants: ["aaa", "bbb"] },
  ],
};

/** Answers or fails for each tenant, and records which were asked. */
function lookupFrom(answers: Record<string, string | Error>) {
  const asked: string[] = [];
  return {
    asked,
    lookup: async (tenantId: string) => {
      asked.push(tenantId);
      const answer = answers[tenantId] ?? new TypeError("unreachable");
      if (answer instanceof Error) throw answer;
      return { tenant_id: answer };
    },
  };
}

test("the default tenant is asked first, and its answer is used", async () => {
  const { asked, lookup } = lookupFrom({ bbb: "ccc" });
  assert.equal(await findAccountTenant(table, lookup), "ccc");
  assert.deepEqual(asked, ["bbb"]);
});

test("the next tenants in table order are asked when one does not answer or fails", async () => {
  const { asked, lookup } = lookupFrom({
    ccc: new APIError(503),
    aaa: "bbb",
  });
  assert.equal(await findAccountTenant(table, lookup), "bbb");
  assert.deepEqual(asked, ["bbb", "ccc", "aaa"]);
});

test("a tenant that is too slow is passed over", async () => {
  const asked: string[] = [];
  const tenantId = await findAccountTenant(
    table,
    (tenant, signal) => {
      asked.push(tenant);
      if (tenant !== "bbb") return Promise.resolve({ tenant_id: "aaa" });
      return new Promise((_, reject) => {
        // Keeps the process alive: the timeout signal's timer does not.
        const alive = setTimeout(() => {}, 1000);
        signal.addEventListener("abort", () => {
          clearTimeout(alive);
          reject(signal.reason);
        });
      });
    },
    10,
  );
  assert.equal(tenantId, "aaa");
  assert.deepEqual(asked, ["bbb", "ccc"]);
});

test("the directory is down only when every tenant fails", async () => {
  const { asked, lookup } = lookupFrom({});
  await assert.rejects(
    findAccountTenant(table, lookup),
    AccountDirectoryUnavailableError,
  );
  assert.deepEqual(asked, ["bbb", "ccc", "aaa"]);
});

test("a refusal such as 429 is not tried elsewhere", async () => {
  for (const status of [400, 404, 429]) {
    const refusal = new APIError(status);
    const { asked, lookup } = lookupFrom({ bbb: refusal, ccc: "aaa" });
    await assert.rejects(findAccountTenant(table, lookup), refusal);
    assert.deepEqual(asked, ["bbb"]);
  }
});

test("an answer outside the table is refused", async () => {
  const { asked, lookup } = lookupFrom({ bbb: "zzz" });
  await assert.rejects(findAccountTenant(table, lookup), /unknown region/);
  assert.deepEqual(asked, ["bbb"]);
});

test("a choice names a tenant only when it is complete", () => {
  assert.equal(chosenTenant(table, {}), undefined);
  assert.equal(chosenTenant(table, { data_country: "IN" }), "ccc");
  assert.equal(chosenTenant(table, { data_country: "CA" }), undefined);
  assert.equal(
    chosenTenant(table, { data_country: "CA", location: "west" }),
    "bbb",
  );
  assert.equal(
    chosenTenant(table, { data_country: "CA", location: "north" }),
    undefined,
  );
});

test("a choice is used only while no tenant can look accounts up", async () => {
  const choice = { data_country: "IN" } as const;
  const seen: boolean[] = [];
  const onDirectory = (down: boolean) => seen.push(down);

  const up = lookupFrom({ bbb: "aaa" });
  assert.equal(await homeTenant(table, up.lookup, choice, onDirectory), "aaa");

  const down = lookupFrom({});
  assert.equal(
    await homeTenant(table, down.lookup, choice, onDirectory),
    "ccc",
  );
  await assert.rejects(
    homeTenant(table, down.lookup, {}, onDirectory),
    AccountDirectoryUnavailableError,
  );
  assert.deepEqual(seen, [false, true, true]);
});
