import assert from "node:assert/strict";
import { test } from "node:test";
import { Autosaver, type StoredCopy, type WorkingCopy } from "./autosave.ts";

class Lost extends Error {}
class Conflict extends Error {}
class Refused extends Error {}

/** A fake clock and a fake API that stores like the real one. */
function editor() {
  let time = 0;
  let timers: { at: number; run: () => void }[] = [];
  let stored: StoredCopy = { title: "", body: "", tags: [], revision: 1 };
  const sent: StoredCopy[] = [];
  const held: (() => void)[] = [];
  const api = {
    /** Each save waits until `answer` is called. */
    hold: false,
    /** The next save fails: before it stores, or after. */
    fail: undefined as "unsent" | "answer-lost" | "refused" | undefined,
    get stored() {
      return stored;
    },
    write(change: Partial<WorkingCopy>) {
      stored = { ...stored, ...change, revision: stored.revision + 1 };
    },
    answer() {
      held.shift()?.();
    },
    sent,
  };
  const saver = new Autosaver<{ revision: number }>(stored, 0, {
    async save(request) {
      sent.push(request);
      if (api.hold) await new Promise<void>((done) => held.push(done));
      const fail = api.fail;
      api.fail = undefined;
      if (fail === "unsent") throw new Lost();
      if (fail === "refused") throw new Refused();
      if (request.revision !== stored.revision) throw new Conflict();
      const { revision: _, ...copy } = request;
      api.write(copy);
      if (fail === "answer-lost") throw new Lost();
      return { revision: stored.revision };
    },
    read: async () => stored,
    classify: (error) =>
      error instanceof Conflict
        ? "conflict"
        : error instanceof Lost
          ? "lost"
          : "refused",
    invalid: (copy) => (copy.title.length > 5 ? "title" : undefined),
    saved: () => {},
    now: () => time,
    schedule(run, delay) {
      const timer = { at: time + delay, run };
      timers.push(timer);
      return () => {
        timers = timers.filter((other) => other !== timer);
      };
    },
  });
  const settled = () => new Promise((done) => setImmediate(done));
  /** Moves the clock, running each timer at its time. */
  async function pass(milliseconds: number) {
    const end = time + milliseconds;
    for (;;) {
      await settled();
      const due = timers
        .filter((timer) => timer.at <= end)
        .sort((a, b) => a.at - b.at)[0];
      if (!due) break;
      timers = timers.filter((other) => other !== due);
      time = due.at;
      due.run();
    }
    time = end;
    await settled();
  }
  return { saver, api, pass };
}

const status = (saver: Autosaver<{ revision: number }>) =>
  saver.getSnapshot().status;

test("a burst of edits makes one request, 3 s after the last", async () => {
  const { saver, api, pass } = editor();
  for (const body of ["a", "ab", "abc"]) {
    saver.edit({ body });
    await pass(1_000);
  }
  assert.equal(api.sent.length, 0);
  assert.equal(status(saver), "saving");
  assert.equal(saver.unsaved(), true);
  await pass(2_000);
  assert.deepEqual(
    api.sent.map((request) => request.body),
    ["abc"],
  );
  assert.equal(status(saver), "saved");
  assert.equal(saver.unsaved(), false);
});

test("continuous typing is saved at least every 30 s", async () => {
  const { saver, api, pass } = editor();
  for (let second = 1; second <= 65; second += 1) {
    saver.edit({ body: "x".repeat(second) });
    await pass(1_000);
  }
  assert.deepEqual(
    api.sent.map((request) => request.body.length),
    [30, 60],
  );
});

test("an edit during a request waits for its answer", async () => {
  const { saver, api, pass } = editor();
  api.hold = true;
  saver.edit({ body: "one" });
  await pass(3_000);
  saver.edit({ body: "two" });
  await pass(10_000);
  assert.equal(api.sent.length, 1);
  api.answer();
  await pass(0);
  assert.equal(api.sent.length, 2);
  assert.equal(api.sent[1]?.revision, 2);
  api.answer();
  await pass(0);
  assert.equal(api.stored.body, "two");
  assert.equal(status(saver), "saved");
});

test("a network error shows Not saved until Retry succeeds", async () => {
  const { saver, api, pass } = editor();
  api.fail = "unsent";
  saver.edit({ body: "one" });
  await pass(60_000);
  assert.equal(api.sent.length, 1);
  assert.equal(status(saver), "failed");
  assert.equal(saver.unsaved(), true);
  await saver.retry();
  assert.equal(api.stored.body, "one");
  assert.equal(status(saver), "saved");
});

test("another writer's text stops autosave and is never overwritten", async () => {
  const { saver, api, pass } = editor();
  api.write({ body: "theirs" });
  saver.edit({ body: "mine" });
  await pass(3_000);
  assert.equal(status(saver), "conflict");
  saver.edit({ body: "mine again" });
  await pass(60_000);
  assert.equal(api.sent.length, 1);
  assert.equal(api.stored.body, "theirs");
  assert.equal(await saver.settle(), undefined);
  assert.equal(saver.current.body, "mine again");
  saver.reset(api.stored);
  assert.equal(status(saver), "saved");
  assert.equal(saver.current.body, "theirs");
});

test("a save whose answer was lost is not a conflict", async () => {
  const { saver, api, pass } = editor();
  api.fail = "answer-lost";
  saver.edit({ title: "T ", body: "one" });
  await pass(3_000);
  assert.equal(status(saver), "failed");
  saver.edit({ body: "one two" });
  await pass(3_000);
  assert.equal(status(saver), "saved");
  assert.equal(api.stored.body, "one two");
  assert.equal(api.stored.title, "T");
});

test("a lost answer followed by another writer is a conflict", async () => {
  const { saver, api, pass } = editor();
  api.fail = "answer-lost";
  saver.edit({ body: "one" });
  await pass(3_000);
  api.write({ body: "theirs" });
  await saver.retry();
  assert.equal(status(saver), "conflict");
  assert.equal(api.stored.body, "theirs");
});

test("undoing after a lost answer still corrects the stored text", async () => {
  const { saver, api, pass } = editor();
  api.fail = "answer-lost";
  saver.edit({ body: "one" });
  await pass(3_000);
  saver.edit({ body: "" });
  assert.equal(saver.unsaved(), true);
  await pass(3_000);
  assert.equal(api.stored.body, "");
  assert.equal(status(saver), "saved");
});

test("settle sends a pending edit and gives its revision", async () => {
  const { saver, api, pass } = editor();
  api.hold = true;
  saver.edit({ body: "one" });
  await pass(3_000);
  saver.edit({ body: "two" });
  const settling = saver.settle();
  api.answer();
  await pass(0);
  api.answer();
  assert.equal(await settling, 3);
  assert.equal(api.stored.body, "two");
  await pass(60_000);
  assert.equal(api.sent.length, 2);
});

test("settle gives no revision when the save is refused", async () => {
  const { saver, api } = editor();
  api.fail = "refused";
  saver.edit({ body: "one" });
  assert.equal(await saver.settle(), undefined);
  assert.equal(status(saver), "failed");
});

test("a copy over a limit is not sent", async () => {
  const { saver, api, pass } = editor();
  saver.edit({ title: "too long" });
  await pass(3_000);
  assert.equal(api.sent.length, 0);
  assert.equal(saver.getSnapshot().invalid, "title");
  assert.equal(await saver.settle(), undefined);
  saver.edit({ title: "ok" });
  await pass(3_000);
  assert.equal(status(saver), "saved");
});

test("a paused saver sends nothing until it resumes", async () => {
  const { saver, api, pass } = editor();
  saver.pause();
  saver.edit({ body: "one" });
  await pass(60_000);
  assert.equal(api.sent.length, 0);
  saver.resume();
  await pass(0);
  assert.equal(api.sent.length, 1);
});
