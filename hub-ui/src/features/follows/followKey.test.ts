import assert from "node:assert/strict";
import test from "node:test";
import { HubFollowUnavailableError } from "typespec/problem/hub/follows";
import { followFailureEndsKey } from "./followKey.ts";

test("a definite failure rotates the follow key and an unknown one does not", () => {
  for (const type of [
    "vetchium-problem-details/hub-follow-refused",
    "vetchium-problem-details/hub-follow-blocked-by-you",
    "vetchium-problem-details/hub-follow-limit-reached",
    "vetchium-problem-details/hub-follow-conflict",
  ]) {
    assert.equal(followFailureEndsKey(type), true, type);
  }
  assert.equal(followFailureEndsKey(HubFollowUnavailableError.type), false);
  assert.equal(followFailureEndsKey(undefined), false);
  assert.equal(
    followFailureEndsKey("vetchium-problem-details/internal-server-error"),
    false,
  );
});
