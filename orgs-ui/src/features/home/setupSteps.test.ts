import assert from "node:assert/strict";
import test from "node:test";
import { setupSteps } from "./setupSteps.ts";

const fresh = { openings: 0, seats: 1, changesPlan: true, paid: false };

test("a new Org gets every step its user may do", () => {
  assert.deepEqual(setupSteps(fresh), [
    { key: "opening", done: false },
    { key: "people", done: false },
    { key: "plan", done: false },
  ]);
  assert.deepEqual(
    setupSteps({ ...fresh, seats: undefined, changesPlan: false }),
    [{ key: "opening", done: false }],
  );
});

test("a finished step stays, marked done, while another is left", () => {
  assert.deepEqual(setupSteps({ ...fresh, openings: 2, paid: true }), [
    { key: "opening", done: true },
    { key: "people", done: false },
    { key: "plan", done: true },
  ]);
});

test("staying on Free never keeps the steps on Home", () => {
  assert.deepEqual(setupSteps({ ...fresh, openings: 1, seats: 2 }), []);
  assert.deepEqual(
    setupSteps({ ...fresh, openings: undefined, seats: undefined }),
    [],
  );
});
