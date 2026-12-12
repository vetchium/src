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

// HubFollowLimit names which follow limit the caller reached (PST-FOL-004).
type HubFollowLimit string

const (
	// HubFollowLimitFollowing is 5,000 users followed, pending or not.
	HubFollowLimitFollowing HubFollowLimit = "following"
	// HubFollowLimitDaily is 200 follows in the last 24 hours.
	HubFollowLimitDaily HubFollowLimit = "daily"
)

// HubFollowLimitReachedDetails is the Go companion of TypeSpec's
// HubFollowLimitReachedDetails: Details plus the limit reached.
type HubFollowLimitReachedDetails struct {
	problem.Details
	Limit HubFollowLimit `json:"limit"`
}

func HubFollowLimitReachedProblem(limit HubFollowLimit) HubFollowLimitReachedDetails {
	return HubFollowLimitReachedDetails{
		Details: HubFollowLimitReachedError, Limit: limit,
	}
}

var HubFollowUnavailableError = problem.Details{
	Type:   "vetchium-problem-details/hub-follow-unavailable",
	Title:  "Follow unavailable",
	Status: 503,
	Detail: "The region of this user did not answer. Try again later",
}

var HubUserSearchUnavailableError = problem.Details{
	Type:   "vetchium-problem-details/hub-user-search-unavailable",
	Title:  "The region did not answer",
	Status: 503,
	Detail: "The region you searched did not answer. Try again later",
}
