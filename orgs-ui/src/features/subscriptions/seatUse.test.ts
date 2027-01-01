import assert from "node:assert/strict";
import test from "node:test";
import { seatUse } from "./seatUse.ts";

test("seat use warns from 80 percent and is full at the cap", () => {
  const level = (used: number, limit: number) =>
    seatUse({ seats_in_use: used, seat_limit: limit });
  assert.equal(level(3, 5), "normal");
  assert.equal(level(4, 5), "low");
  assert.equal(level(39, 50), "normal");
  assert.equal(level(40, 50), "low");
  assert.equal(level(5, 5), "full");
  assert.equal(level(6, 5), "full");
});

test("seat use does not judge a plan without a known cap", () => {
  assert.equal(seatUse({ seats_in_use: 3, seat_limit: 0 }), "normal");
});
