import assert from "node:assert/strict";
import { test } from "node:test";
import {
  normalizeRepeatPostRequest,
  validateRepeatPostRequest,
  validateUndoRepeatRequest,
} from "./repeats.ts";

const id = "0123456789abcdefghij0123456789abcdefghij";
const handle = "abcde000-123456789ab";

test("repeat requests trim the owner and validate each field", () => {
  const request = { owner: `  ${handle}  `, post_id: id };
  const normalized = normalizeRepeatPostRequest(request);
  assert.equal(request.owner, `  ${handle}  `);
  assert.equal(normalized.owner, handle);
  assert.deepEqual(validateRepeatPostRequest(normalized), []);
  assert.deepEqual(
    validateRepeatPostRequest({ owner: "BAD address", post_id: id }),
    ["owner"],
  );
  assert.deepEqual(validateRepeatPostRequest({ owner: handle, post_id: "x" }), [
    "post_id",
  ]);
  assert.deepEqual(validateRepeatPostRequest({ owner: "", post_id: "" }), [
    "owner",
    "post_id",
  ]);
});

test("undo-repeat requests need a post ID", () => {
  assert.deepEqual(validateUndoRepeatRequest({ post_id: id }), []);
  for (const post_id of ["", "x", `${id}0`]) {
    assert.deepEqual(validateUndoRepeatRequest({ post_id }), ["post_id"]);
  }
});
