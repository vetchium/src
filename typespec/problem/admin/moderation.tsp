import "../details.tsp";

namespace Vetchium.Problem;

const ModerationCaseNotFoundError = #{
  type: "vetchium-problem-details/moderation-case-not-found",
  title: "Moderation case not found",
  status: 404,
  detail: "No moderation case has that ID",
};
alias ModerationCaseNotFoundErrorResponse = Response<
  404,
  typeof ModerationCaseNotFoundError
>;

const ModerationCaseVersionConflictError = #{
  type: "vetchium-problem-details/moderation-case-version-conflict",
  title: "Moderation case version conflict",
  status: 409,
  detail: "The case changed since it was read",
};
alias ModerationCaseVersionConflictErrorResponse = Response<
  409,
  typeof ModerationCaseVersionConflictError
>;

const ModerationStateConflictError = #{
  type: "vetchium-problem-details/moderation-state-conflict",
  title: "Moderation state conflict",
  status: 409,
  detail: "The action is not allowed in the target's current state",
};
alias ModerationStateConflictErrorResponse = Response<
  409,
  typeof ModerationStateConflictError
>;

const ModerationTargetNotFoundError = #{
  type: "vetchium-problem-details/moderation-target-not-found",
  title: "Moderation target not found",
  status: 404,
  detail: "This tenant holds nothing at that reference. Another tenant can hold it",
};
alias ModerationTargetNotFoundErrorResponse = Response<
  404,
  typeof ModerationTargetNotFoundError
>;
