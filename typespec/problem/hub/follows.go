package hub

import "github.com/vetchium/src/typespec/problem"

var HubFollowRefusedError = problem.Details{
	Type:   "vetchium-problem-details/hub-follow-refused",
	Title:  "You can't follow this user",
	Status: 403,
	Detail: "This user does not accept your follow",
}

var HubFollowBlockedByYouError = problem.Details{
	Type:   "vetchium-problem-details/hub-follow-blocked-by-you",
	Title:  "You blocked this user",
	Status: 409,
	Detail: "Unblock this user before you follow them",
}

var HubFollowConflictError = problem.Details{
	Type:   "vetchium-problem-details/hub-follow-conflict",
	Title:  "Follow changed",
	Status: 409,
	Detail: "Your follow changed while this request ran. Try again",
}

var HubFollowLimitReachedError = problem.Details{
	Type:   "vetchium-problem-details/hub-follow-limit-reached",
	Title:  "Follow limit reached",
	Status: 429,
	Detail: "You follow the most users allowed, or followed too many today",
}

var HubFollowUnavailableError = problem.Details{
	Type:   "vetchium-problem-details/hub-follow-unavailable",
	Title:  "Follow unavailable",
	Status: 503,
	Detail: "The region of this user did not answer. Try again later",
}
