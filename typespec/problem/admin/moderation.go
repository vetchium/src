package admin

import "github.com/vetchium/src/typespec/problem"

var ModerationCaseNotFoundError = problem.Details{
	Type:   "vetchium-problem-details/moderation-case-not-found",
	Title:  "Moderation case not found",
	Status: 404,
	Detail: "No moderation case has that ID",
}

var ModerationCaseVersionConflictError = problem.Details{
	Type:   "vetchium-problem-details/moderation-case-version-conflict",
	Title:  "Moderation case version conflict",
	Status: 409,
	Detail: "The case changed since it was read",
}

var ModerationStateConflictError = problem.Details{
	Type:   "vetchium-problem-details/moderation-state-conflict",
	Title:  "Moderation state conflict",
	Status: 409,
	Detail: "The action is not allowed in the target's current state",
}

var ModerationTargetNotFoundError = problem.Details{
	Type:   "vetchium-problem-details/moderation-target-not-found",
	Title:  "Moderation target not found",
	Status: 404,
	Detail: "This tenant holds nothing at that reference. Another tenant can hold it",
}
