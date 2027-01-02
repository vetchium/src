import assert from "node:assert/strict";
import { test } from "node:test";
import * as moderation from "./moderation.ts";

test("names the moderation command and events", () => {
  assert.equal(moderation.HubReportSubmitKind, "hub-report-submit");
  assert.equal(moderation.HubReplyModeratedKind, "hub-reply-moderated");
  assert.equal(moderation.HubAccountModeratedKind, "hub-account-moderated");
  assert.equal(
    moderation.AggregateHubAccountModeration,
    "hub_account_moderation",
  );
});
