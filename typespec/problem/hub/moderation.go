package hub

import "github.com/vetchium/src/typespec/problem"

var ReportTargetNotFoundError = problem.Details{
	Type:   "vetchium-problem-details/hub-report-target-not-found",
	Title:  "Report target not found",
	Status: 404,
	Detail: "Nothing you can read is at that address",
}

var ReportOwnTargetError = problem.Details{
	Type:   "vetchium-problem-details/hub-report-own-target",
	Title:  "You can't report your own item",
	Status: 422,
	Detail: "Report an item that someone else owns",
}

var ReportLimitReachedError = problem.Details{
	Type:   "vetchium-problem-details/hub-report-limit-reached",
	Title:  "Report limit reached",
	Status: 429,
	Detail: "You reached your limit of reports for today",
}

var ReportUnavailableError = problem.Details{
	Type:   "vetchium-problem-details/hub-report-unavailable",
	Title:  "Report unavailable",
	Status: 503,
	Detail: "The region that holds the item did not answer. Try again later",
}

var ContentHiddenError = problem.Details{
	Type:   "vetchium-problem-details/hub-content-hidden",
	Title:  "Content hidden",
	Status: 409,
	Detail: "Vetchium hid this content, so you cannot change it",
}
