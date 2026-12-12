import assert from "node:assert/strict";
import { test } from "node:test";

import {
  normalizePeerSearchUsersRequest,
  normalizeRelaySearchUsersRequest,
  normalizeSearchUsersRequest,
  validatePeerSearchUsersRequest,
  validateRelaySearchUsersRequest,
  validateSearchUsersRequest,
} from "./search.ts";

const did = "01987aef-1234-7abc-8abc-123456789abc";
const handle = "abcde000-123456789ab";

function validate(query: string): string[] {
  return validateSearchUsersRequest(
    normalizeSearchUsersRequest({ region: "sgp", query }),
  );
}

test("search normalizes on a copy", () => {
  const request = { region: "sgp", query: "  ann  " };
  const normalized = normalizeSearchUsersRequest(request);
  assert.equal(request.query, "  ann  ");
  assert.equal(normalized.query, "ann");
  assert.deepEqual(validateSearchUsersRequest(normalized), []);
});

test("search query counts code points after trimming", () => {
  const cases: [string, boolean][] = [
    ["", false],
    ["a", false],
    ["ab", true],
    ["éé", true],
    ["é", false],
    ["😀😀", true],
    ["😀", false],
    ["é".repeat(64), true],
    ["é".repeat(65), false],
    ["a".repeat(64), true],
    ["a".repeat(65), false],
    ["   ", false],
    ["  a  ", false],
    ["a\0b", false],
  ];
  for (const [query, ok] of cases)
    assert.deepEqual(
      validate(query),
      ok ? [] : ["query"],
      JSON.stringify(query),
    );
});

test("search checks region, limit, and key", () => {
  for (const region of ["", "SGP", "bad region", "IN"])
    assert.deepEqual(validateSearchUsersRequest({ region, query: "ab" }), [
      "region",
    ]);
  for (const [limit, ok] of [
    [0, false],
    [1, true],
    [50, true],
    [51, false],
  ] as const)
    assert.deepEqual(
      validateSearchUsersRequest({ region: "sgp", query: "ab", limit }),
      ok ? [] : ["limit"],
    );
  assert.deepEqual(
    validateSearchUsersRequest({
      region: "sgp",
      query: "ab",
      pagination_key: "",
    }),
    ["pagination_key"],
  );
  assert.deepEqual(
    validateSearchUsersRequest({
      region: "",
      query: "a",
      limit: 0,
      pagination_key: "",
    }),
    ["region", "query", "limit", "pagination_key"],
  );
});

test("peer search validates the viewer, query, limit, and position", () => {
  const valid = {
    viewer_hub_user_did: did,
    viewer_handle: handle,
    query: " ab ",
    limit: 20,
    after: { prefix_rank: 1, sort_name: "ann", handle },
  };
  const normalized = normalizePeerSearchUsersRequest(valid);
  assert.equal(valid.query, " ab ");
  assert.deepEqual(validatePeerSearchUsersRequest(normalized), []);
  assert.deepEqual(
    validatePeerSearchUsersRequest({
      viewer_hub_user_did: "x",
      viewer_handle: "y",
      query: "a",
      limit: 51,
      after: { prefix_rank: 2, sort_name: "", handle: "z" },
    }),
    [
      "viewer_hub_user_did",
      "viewer_handle",
      "query",
      "limit",
      "after.prefix_rank",
      "after.sort_name",
      "after.handle",
    ],
  );
  for (const limit of [0, 51])
    assert.deepEqual(validatePeerSearchUsersRequest({ ...normalized, limit }), [
      "limit",
    ]);
  assert.deepEqual(
    validatePeerSearchUsersRequest({ ...normalized, query: "a\0b" }),
    ["query"],
  );
});

test("relay search prefixes peer fields", () => {
  const request = {
    tenant: "usa1",
    search: {
      viewer_hub_user_did: did,
      viewer_handle: handle,
      query: "  ab",
      limit: 20,
    },
  };
  const normalized = normalizeRelaySearchUsersRequest(request);
  assert.equal(request.search.query, "  ab");
  assert.deepEqual(validateRelaySearchUsersRequest(normalized), []);
  assert.deepEqual(
    validateRelaySearchUsersRequest({
      tenant: "BAD",
      search: { ...normalized.search, limit: 0 },
    }),
    ["tenant", "search.limit"],
  );
});
