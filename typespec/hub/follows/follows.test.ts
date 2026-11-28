import assert from "node:assert/strict";
import { test } from "node:test";

import { followerRanges, isFollowerRange } from "../profile/public.ts";
import {
  isFollowState,
  normalizeFollowUserRequest,
  validateFollowUserRequest,
  validateListFollowingRequest,
} from "./follows.ts";

test("follow user request normalizes and validates the address", () => {
  const request = { user: "  abcde000-123456789ab  " };
  const normalized = normalizeFollowUserRequest(request);
  assert.equal(request.user, "  abcde000-123456789ab  ");
  assert.deepEqual(validateFollowUserRequest(normalized), []);
  for (const user of ["", "BAD address", "api"]) {
    assert.deepEqual(validateFollowUserRequest({ user }), ["user"]);
  }
});

test("list following bounds the limit and the key", () => {
  assert.deepEqual(validateListFollowingRequest({}), []);
  assert.deepEqual(validateListFollowingRequest({ limit: 1 }), []);
  assert.deepEqual(validateListFollowingRequest({ limit: 50 }), []);
  assert.deepEqual(validateListFollowingRequest({ limit: 0 }), ["limit"]);
  assert.deepEqual(validateListFollowingRequest({ limit: 51 }), ["limit"]);
  assert.deepEqual(validateListFollowingRequest({ pagination_key: "" }), [
    "pagination_key",
  ]);
});

test("follow states and follower ranges are closed sets", () => {
  assert.equal(isFollowState("pending"), true);
  assert.equal(isFollowState("following"), true);
  assert.equal(isFollowState("none"), false);
  assert.deepEqual(followerRanges, [
    "none",
    "1-9",
    "10-99",
    "100-999",
    "1000-9999",
    "10000-99999",
    "100000+",
  ]);
  assert.equal(isFollowerRange("100000+"), true);
  assert.equal(isFollowerRange("1"), false);
});
