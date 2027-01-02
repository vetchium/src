import assert from "node:assert/strict";
import { test } from "node:test";
import {
  isModerationDecisionReasonCode,
  isModerationReasonCodeForm,
  isModerationReportReasonCode,
  moderationDecisionReasonCodes,
  moderationReasonGroup,
  moderationReportReasonCodes,
} from "../../common/moderation.ts";
import {
  normalizeReportRequest,
  type ReportRequest,
  type ReportTarget,
  validateReportRequest,
  validateReportTarget,
} from "./moderation.ts";

const address = "priya-k4m2";
const postID = "0123456789abcdefghij0123456789abcdefghij";

const targets: ReportTarget[] = [
  { type: "post", owner: address, post_id: postID },
  { type: "article", owner: address, post_id: postID },
  { type: "reply", owner: address, post_id: postID, reply_id: postID },
  { type: "opening", domain: "example.com", opening_number: 1 },
  { type: "hub_user", address },
  { type: "org", domain: "example.com" },
];

const members = {
  owner: address,
  post_id: postID,
  reply_id: postID,
  domain: "example.com",
  opening_number: 1,
  address,
};

test("each target takes exactly its members", () => {
  for (const target of targets) {
    assert.deepEqual(validateReportTarget(target), [], target.type);
    for (const [name, value] of Object.entries(members)) {
      const changed: Record<string, unknown> = { ...target };
      if (name in changed) delete changed[name];
      else changed[name] = value;
      assert.deepEqual(
        validateReportTarget(changed as unknown as ReportTarget),
        [`target.${name}`],
        `${target.type} with ${name} flipped`,
      );
    }
  }
  assert.deepEqual(
    validateReportTarget({ type: "message" } as unknown as ReportTarget),
    ["target.type"],
  );
});

test("validates the reason and the note", () => {
  const cases: [string, string | undefined, string[]][] = [
    ["V101", undefined, []],
    ["V101", "a".repeat(1000), []],
    ["V101", "a".repeat(1001), ["note"]],
    ["V101", "  ", ["note"]],
    ["V901", undefined, ["note"]],
    ["V901", "why", []],
    ["V303", undefined, ["reason_code"]],
    ["V402", undefined, ["reason_code"]],
    ["V777", undefined, ["reason_code"]],
  ];
  for (const [reason, note, want] of cases) {
    const request = {
      target: targets[0],
      reason_code: reason,
      note,
    } as ReportRequest;
    assert.deepEqual(
      validateReportRequest(normalizeReportRequest(request)),
      want,
      `${reason} ${note?.length}`,
    );
  }
});

test("holds the reason catalog", () => {
  assert.equal(moderationDecisionReasonCodes.length, 16);
  assert.equal(moderationReportReasonCodes.length, 14);
  assert.ok(isModerationDecisionReasonCode("V402"));
  assert.ok(!isModerationReportReasonCode("V402"));
  assert.ok(isModerationReasonCodeForm("V777"));
  assert.ok(!isModerationDecisionReasonCode("V777"));
  assert.equal(moderationReasonGroup("V205"), "harm_to_people");
  assert.equal(moderationReasonGroup("V501"), undefined);
});
