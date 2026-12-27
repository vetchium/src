import assert from "node:assert/strict";
import test from "node:test";
import type { RegionTable } from "@vetchium/portal-ui/regions";
import production from "@vetchium/portal-ui/regions/production.json" with {
  type: "json",
};
import { unavailableLocations } from "./unavailableLocations.ts";

const table = production as unknown as RegionTable;

test("unanswered tenants are named by their locations", () => {
  const [first, second] = table.tenants;
  assert.ok(first && second);
  const locations = unavailableLocations(table, [
    first.tenantId,
    second.tenantId,
    first.tenantId,
  ]);
  assert.deepEqual(locations, [...new Set([first.location, second.location])]);
});

test("a tenant that the table lacks leaves every location unnamed", () => {
  const [first] = table.tenants;
  assert.ok(first);
  assert.equal(
    unavailableLocations(table, [first.tenantId, "zz-absent"]),
    null,
  );
});
