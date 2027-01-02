import assert from "node:assert/strict";
import { test } from "node:test";
import {
  type ModerationDecisionRequest,
  normalizeModerationDecisionRequest,
  validateDismissModerationReportsRequest,
  validateGetModerationCaseRequest,
  validateListModerationCasesRequest,
  validateModerationDecisionRequest,
  validateModerationReversalRequest,
  validateOpenModerationCaseRequest,
} from "./moderation.ts";

const caseID = "01920000-0000-7000-8000-000000000001";

test("validates the case reads", () => {
  assert.deepEqual(validateListModerationCasesRequest({}), []);
  assert.deepEqual(
    validateListModerationCasesRequest({ reason_code: "V777", limit: 50 }),
    [],
  );
  assert.deepEqual(
    validateListModerationCasesRequest({
      state: "x",
      target_type: "x",
      reason_code: "x",
      status: "x",
      limit: 51,
    } as never),
    ["state", "target_type", "reason_code", "status", "limit"],
  );
  assert.deepEqual(validateListModerationCasesRequest({ limit: 0 }), ["limit"]);
  assert.deepEqual(validateGetModerationCaseRequest({ case_id: caseID }), []);
  assert.deepEqual(validateGetModerationCaseRequest({ case_id: "x" }), [
    "case_id",
  ]);
});

test("validates the case reference", () => {
  const validate = (reference: string) =>
    validateOpenModerationCaseRequest({ reference });
  assert.deepEqual(validate("a".repeat(2048)), []);
  assert.deepEqual(validate("a".repeat(2049)), ["reference"]);
  assert.deepEqual(validate("  "), ["reference"]);
});

test("validates a decision", () => {
  const validate = (change: Partial<ModerationDecisionRequest>) =>
    validateModerationDecisionRequest(
      normalizeModerationDecisionRequest({
        case_id: caseID,
        version: 1,
        reason_code: "V101",
        ...change,
      }),
    );
  assert.deepEqual(validate({ reason_code: "V402" }), []);
  assert.deepEqual(validate({ reason_code: "V777" as never }), ["reason_code"]);
  assert.deepEqual(validate({ reason_code: "V901" }), ["author_text"]);
  assert.deepEqual(
    validate({ reason_code: "V901", author_text: "a".repeat(1000) }),
    [],
  );
  assert.deepEqual(validate({ author_text: "a".repeat(1001) }), [
    "author_text",
  ]);
  assert.deepEqual(validate({ internal_note: "a".repeat(2000) }), []);
  assert.deepEqual(validate({ internal_note: "a".repeat(2001) }), [
    "internal_note",
  ]);
});

test("validates a dismissal and a reversal", () => {
  assert.deepEqual(
    validateDismissModerationReportsRequest({ case_id: caseID, version: 1 }),
    [],
  );
  assert.deepEqual(
    validateModerationReversalRequest({ case_id: "x", version: 0 }),
    ["case_id", "version"],
  );
});
