import assert from "node:assert/strict";
import test from "node:test";
import {
  authorReplyReportTarget,
  postReportTarget,
  replyReportTarget,
} from "./targets.ts";

const owner = { handle: "asha", display_name: "Asha" };

test("a post or an Article of another user can be reported", () => {
  for (const [kind, type] of [
    ["post", "post"],
    ["quote", "post"],
    ["article", "article"],
  ] as const) {
    const post = { post_id: "p1", kind, owner };
    assert.deepEqual(postReportTarget(post, "bala"), {
      type,
      owner: "asha",
      post_id: "p1",
    });
    assert.equal(postReportTarget(post, "asha"), undefined);
    assert.equal(postReportTarget(post, undefined), undefined);
  }
});

test("only a live reply of another user can be reported", () => {
  const reply = { reply_id: "r1", post_id: "p1", author_handle: "bala" };
  const live = { ...reply, state: "live" } as const;
  assert.deepEqual(replyReportTarget(live, "asha", "asha"), {
    type: "reply",
    owner: "asha",
    post_id: "p1",
    reply_id: "r1",
  });
  assert.equal(replyReportTarget(live, "asha", "bala"), undefined);
  for (const state of ["hidden", "placeholder"] as const) {
    assert.equal(
      replyReportTarget({ ...reply, state }, "asha", "asha"),
      undefined,
    );
  }
});

test("a reply on another user's Replies tab can be reported", () => {
  const reply = { reply_id: "r1", post_id: "p1", post_owner_handle: "asha" };
  const live = { ...reply, state: "live" } as const;
  assert.deepEqual(authorReplyReportTarget(live, "bala", "asha"), {
    type: "reply",
    owner: "asha",
    post_id: "p1",
    reply_id: "r1",
  });
  assert.equal(authorReplyReportTarget(live, "bala", "bala"), undefined);
  assert.equal(
    authorReplyReportTarget(
      { ...reply, state: "post_removed" },
      "bala",
      "asha",
    ),
    undefined,
  );
});
