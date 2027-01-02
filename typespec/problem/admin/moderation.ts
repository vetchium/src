import type { Details } from "../details.ts";

export const ModerationCaseNotFoundError: Readonly<Details> = {
  type: "vetchium-problem-details/moderation-case-not-found",
  title: "Moderation case not found",
  status: 404,
  detail: "No moderation case has that ID",
};

export const ModerationCaseVersionConflictError: Readonly<Details> = {
  type: "vetchium-problem-details/moderation-case-version-conflict",
  title: "Moderation case version conflict",
  status: 409,
  detail: "The case changed since it was read",
};

export const ModerationStateConflictError: Readonly<Details> = {
  type: "vetchium-problem-details/moderation-state-conflict",
  title: "Moderation state conflict",
  status: 409,
  detail: "The action is not allowed in the target's current state",
};

export const ModerationTargetNotFoundError: Readonly<Details> = {
  type: "vetchium-problem-details/moderation-target-not-found",
  title: "Moderation target not found",
  status: 404,
  detail:
    "This tenant holds nothing at that reference. Another tenant can hold it",
};
