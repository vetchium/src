import assert from "node:assert/strict";
import test from "node:test";
import { pendingPollInterval, pendingPollSchedule } from "./pollInterval.ts";

test("a pending follow polls every 5 seconds, then every 30 seconds, then stops", () => {
  const { fastUpdates, slowUpdates } = pendingPollSchedule;
  assert.equal(pendingPollInterval(0), 5000);
  assert.equal(pendingPollInterval(fastUpdates - 1), 5000);
  assert.equal(pendingPollInterval(fastUpdates), 30000);
  assert.equal(pendingPollInterval(fastUpdates + slowUpdates - 1), 30000);
  assert.equal(pendingPollInterval(fastUpdates + slowUpdates), false);
  assert.equal(pendingPollInterval(1000), false);
});
