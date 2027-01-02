import assert from "node:assert/strict";
import { test } from "node:test";
import { itemToFocus } from "./itemKeys.ts";

/** Four items of 100px, 10px apart, with the page scrolled by `scrolled`. */
function items(scrolled: number) {
  return [0, 1, 2, 3].map((index) => ({
    top: index * 110 - scrolled,
    bottom: index * 110 + 100 - scrolled,
  }));
}

test("j and k move one item from the focused item and stop at the ends", () => {
  assert.equal(itemToFocus(items(0), 0, 1, 300), 1);
  assert.equal(itemToFocus(items(0), 1, -1, 300), 0);
  assert.equal(itemToFocus(items(0), 0, -1, 300), undefined);
  assert.equal(itemToFocus(items(200), 3, 1, 300), undefined);
});

test("without a focused item the move starts from what the window shows", () => {
  assert.equal(itemToFocus(items(0), -1, 1, 300), 0);
  assert.equal(itemToFocus(items(0), -1, -1, 300), undefined);
  assert.equal(itemToFocus(items(150), -1, 1, 300), 2);
  assert.equal(itemToFocus(items(150), -1, -1, 300), 1);
  assert.equal(itemToFocus(items(900), -1, 1, 300), undefined);
});

test("a focused item scrolled out of view is no longer the start", () => {
  assert.equal(itemToFocus(items(220), 0, 1, 150), 2);
  assert.equal(itemToFocus(items(0), 3, 1, 150), 0);
});

test("an empty list has nowhere to move", () => {
  assert.equal(itemToFocus([], -1, 1, 300), undefined);
  assert.equal(itemToFocus([], -1, -1, 300), undefined);
});
