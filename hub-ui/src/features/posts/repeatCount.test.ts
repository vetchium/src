import assert from "node:assert/strict";
import { test } from "node:test";
import { countRepeat, shownRepeatCount } from "./repeatCount.ts";

test("a Repeat counts at once, until the server's count moves", () => {
  const pending = countRepeat(2, undefined, 1);
  assert.equal(shownRepeatCount(2, pending), 3);
  assert.equal(shownRepeatCount(3, pending), 3);
  assert.equal(shownRepeatCount(5, pending), 5);
});

test("an Undo before the server counted the Repeat cancels it", () => {
  const repeated = countRepeat(0, undefined, 1);
  assert.equal(shownRepeatCount(0, countRepeat(0, repeated, -1)), 0);
});

test("an Undo after the server counted the Repeat takes one away", () => {
  const repeated = countRepeat(0, undefined, 1);
  assert.equal(shownRepeatCount(1, countRepeat(1, repeated, -1)), 0);
});

test("the count never goes below zero", () => {
  assert.equal(countRepeat(0, undefined, -1).shown, 0);
});
