import assert from "node:assert/strict";
import test from "node:test";
import { offeredActions } from "./actions.ts";

const viewer = ["admin:view_moderation"];
const content = { words_removed: false, images: [] };

test("an action without its permission shows disabled", () => {
  assert.deepEqual(
    offeredActions(
      {
        target_type: "post",
        status: "hidden",
        open_reports: 0,
        content,
        allowed_actions: ["restore"],
      },
      ["admin:view_moderation", "admin:moderate_content"],
    ),
    [
      { action: "restore" },
      { action: "delete", missing: "admin:delete_content" },
    ],
  );
  assert.deepEqual(
    offeredActions(
      {
        target_type: "org",
        status: "visible",
        open_reports: 2,
        allowed_actions: [],
      },
      viewer,
    ),
    [
      { action: "dismiss_reports", missing: "admin:moderate_content" },
      { action: "suspend", missing: "admin:suspend_accounts" },
    ],
  );
});

test("content that its author removed offers nothing on it", () => {
  assert.deepEqual(
    offeredActions(
      {
        target_type: "post",
        status: "visible",
        open_reports: 1,
        content: { words_removed: true, images: [] },
        allowed_actions: [],
      },
      viewer,
    ),
    [{ action: "dismiss_reports", missing: "admin:moderate_content" }],
  );
});

test("a granted action that the API withholds stays away", () => {
  assert.deepEqual(
    offeredActions(
      {
        target_type: "article",
        status: "visible",
        open_reports: 0,
        content,
        allowed_actions: [],
      },
      ["admin:view_moderation", "admin:moderate_content"],
    ),
    [],
  );
});
