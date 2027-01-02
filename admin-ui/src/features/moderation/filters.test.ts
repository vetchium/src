import assert from "node:assert/strict";
import test from "node:test";
import { filterSearch, listRequest, readFilters } from "./filters.ts";

const read = (search: string) => readFilters(new URLSearchParams(search));

test("the queue opens on the open cases", () => {
  assert.deepEqual(read(""), { state: "open" });
  assert.equal(filterSearch({ state: "open" }), "");
  assert.deepEqual(listRequest({ state: "open" }, undefined), {
    state: "open",
  });
});

test("filters survive the URL", () => {
  const filters = {
    state: "closed",
    type: "hub_user",
    status: "suspended",
    reason: "V101",
  } as const;
  assert.deepEqual(read(filterSearch(filters)), filters);
  assert.deepEqual(listRequest(filters, "next"), {
    state: "closed",
    target_type: "hub_user",
    status: "suspended",
    reason_code: "V101",
    pagination_key: "next",
  });
});

test("every state asks for no state", () => {
  assert.deepEqual(read("state=all"), { state: "all" });
  assert.deepEqual(listRequest({ state: "all" }, undefined), {});
});

test("values the API would refuse are ignored", () => {
  assert.deepEqual(read("state=x&type=page&status=gone&reason=spam"), {
    state: "open",
  });
});
