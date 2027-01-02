import assert from "node:assert/strict";
import test from "node:test";
import {
  moderationDecisionReasonCodes,
  moderationReportReasonCodes,
} from "typespec/common/moderation";
import { reasonsByGroup, reasonText } from "./reasons.ts";

test("every code is listed once, under its group", () => {
  for (const codes of [
    moderationReportReasonCodes,
    moderationDecisionReasonCodes,
  ]) {
    const groups = reasonsByGroup(codes);
    assert.deepEqual(
      groups.flatMap((entry) => entry.codes),
      [...codes],
    );
    assert.deepEqual(
      groups.map((entry) => entry.group),
      [
        "spam_and_deception",
        "harm_to_people",
        "platform_rules",
        "legal",
        "other",
      ],
    );
  }
});

test("a group without a code is left out", () => {
  assert.deepEqual(reasonsByGroup(["V901"]), [
    { group: "other", codes: ["V901"] },
  ]);
});

test("a code without a name shows alone", () => {
  assert.equal(reasonText("V101", "Spam"), "V101 · Spam");
  assert.equal(reasonText("V777"), "V777");
});
