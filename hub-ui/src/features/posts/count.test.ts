import assert from "node:assert/strict";
import { test } from "node:test";
import { formatCount } from "./count.ts";

test("a count is exact below 1,000 in every supported locale", () => {
  for (const locale of ["en-US", "ta", "de-DE"]) {
    assert.equal(formatCount(0, locale), "0");
    assert.equal(formatCount(7, locale), "7");
    assert.equal(formatCount(999, locale), "999");
  }
});

test("English shows thousands and millions compact", () => {
  assert.equal(formatCount(1234, "en-US"), "1.2K");
  assert.equal(formatCount(12345, "en-US"), "12K");
  assert.equal(formatCount(3_400_000, "en-US"), "3.4M");
});

test("Tamil uses its own compact units", () => {
  assert.equal(formatCount(1234, "ta"), "1.2ஆ");
  assert.equal(formatCount(3_400_000, "ta"), "3.4மி");
});

// German writes thousands in full and compacts from a million.
test("German keeps thousands exact and compacts millions", () => {
  assert.equal(formatCount(1234, "de-DE"), "1234");
  // CLDR separates the unit with a no-break space.
  assert.equal(formatCount(3_400_000, "de-DE"), "3,4\u00a0Mio.");
});
