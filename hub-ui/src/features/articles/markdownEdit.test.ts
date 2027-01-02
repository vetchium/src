import assert from "node:assert/strict";
import { test } from "node:test";
import { type MarkdownAction, markdownEdit } from "./markdownEdit.ts";

/** `[` and `]` mark the selection in `input` and in the result. */
function apply(action: MarkdownAction, input: string): string {
  const start = input.indexOf("«");
  const end = input.indexOf("»") - 1;
  const value = input.replace("«", "").replace("»", "");
  const edit = markdownEdit(action, value, start, end);
  const next = value.slice(0, edit.from) + edit.text + value.slice(edit.to);
  return `${next.slice(0, edit.selectStart)}«${next.slice(
    edit.selectStart,
    edit.selectEnd,
  )}»${next.slice(edit.selectEnd)}`;
}

test("inline marks wrap the selection", () => {
  assert.equal(apply("bold", "a «word» here"), "a **«word»** here");
  assert.equal(apply("italic", "a «»"), "a *«»*");
  assert.equal(apply("code", "a «x» b"), "a `«x»` b");
});

test("a link asks for what is missing", () => {
  assert.equal(apply("link", "see «»"), "see [«»]()");
  assert.equal(apply("link", "see «this»"), "see [this](«»)");
});

test("line marks cover every touched line", () => {
  assert.equal(apply("heading", "Ti«»tle"), "## Ti«»tle");
  assert.equal(apply("list", "on«e\ntw»o\nthree"), "«- one\n- two»\nthree");
  assert.equal(apply("quote", "«one\n»two"), "«> one»\ntwo");
});

test("blocks stand between empty lines", () => {
  assert.equal(apply("formula", "a«»b"), "a\n\n$$\n«»\n$$\n\nb");
  assert.equal(apply("code", "a\n\n«x\ny»"), "a\n\n```\n«x\ny»\n```");
  assert.equal(
    apply("table", "a\n«»"),
    "a\n\n| «» |  |\n| --- | --- |\n|  |  |",
  );
});
