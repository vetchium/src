import assert from "node:assert/strict";
import { test } from "node:test";

import {
  normalizeListTimelineRequest,
  validateListTimelineRequest,
} from "./timeline.ts";

test("timeline request bounds the limit and the key", () => {
  assert.deepEqual(validateListTimelineRequest({}), []);
  for (const limit of [1, 20, 50]) {
    assert.deepEqual(validateListTimelineRequest({ limit }), []);
  }
  for (const limit of [0, 51, 1.5]) {
    assert.deepEqual(validateListTimelineRequest({ limit }), ["limit"]);
  }
  assert.deepEqual(validateListTimelineRequest({ pagination_key: "" }), [
    "pagination_key",
  ]);
  const request = { limit: 5 };
  assert.deepEqual(normalizeListTimelineRequest(request), request);
});
