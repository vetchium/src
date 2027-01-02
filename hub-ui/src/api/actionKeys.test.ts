import assert from "node:assert/strict";
import test from "node:test";
import { createActionKeys } from "./actionKeys.ts";

const lost = new Error("lost");
const refused = new Error("refused");

function sender(outcomes: (Error | undefined)[]) {
  const sent: string[] = [];
  return {
    sent,
    send: async (key: string) => {
      sent.push(key);
      const outcome = outcomes.shift();
      if (outcome) throw outcome;
    },
  };
}

test("a key lasts until a definite answer", async () => {
  const withKey = createActionKeys((error) => error === refused);
  const api = sender([lost, lost, undefined, refused, undefined]);
  await assert.rejects(withKey("a", api.send));
  await assert.rejects(withKey("a", api.send));
  await withKey("a", api.send);
  await assert.rejects(withKey("a", api.send));
  await withKey("a", api.send);
  const [first, second, third, fourth, fifth] = api.sent;
  assert.equal(first, second);
  assert.equal(second, third);
  assert.notEqual(third, fourth);
  assert.notEqual(fourth, fifth);
});

test("each action has its own key", async () => {
  const withKey = createActionKeys(() => false);
  const api = sender([lost, lost]);
  await assert.rejects(withKey("a", api.send));
  await assert.rejects(withKey("b", api.send));
  assert.notEqual(api.sent[0], api.sent[1]);
});
