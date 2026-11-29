import assert from "node:assert/strict";
import test from "node:test";
import {
  pendingPollInterval,
  pendingPollSchedule,
  pendingPollTracker,
} from "./pollInterval.ts";

test("a pending follow polls every 5 seconds, then every 30 seconds, then stops", () => {
  const { fastWindowMilliseconds, slowWindowMilliseconds } =
    pendingPollSchedule;
  assert.equal(pendingPollInterval(0), 5000);
  assert.equal(pendingPollInterval(fastWindowMilliseconds - 1), 5000);
  assert.equal(pendingPollInterval(fastWindowMilliseconds), 30000);
  assert.equal(
    pendingPollInterval(fastWindowMilliseconds + slowWindowMilliseconds - 1),
    30000,
  );
  assert.equal(
    pendingPollInterval(fastWindowMilliseconds + slowWindowMilliseconds),
    false,
  );
});

test("each pending follow gets its own polling budget", () => {
  const track = pendingPollTracker();
  assert.equal(track("a", 1_000), 5000);
  assert.equal(track("a", 1_000 + 299_000), 30000);
  assert.equal(track("a", 1_000 + 300_000), false);
  // The follow ended, and the user follows again later: the budget starts anew.
  assert.equal(track(null, 400_000), false);
  assert.equal(track("a", 500_000), 5000);
  assert.equal(track("a", 500_000 + 61_000), 30000);
  // A pending follow of another user starts its own budget without a gap.
  assert.equal(track("b", 600_000), 5000);
});
