package problem

type RetryAfterSeconds int32

var RateLimitExceededError = Details{
	Type:   "vetchium-problem-details/rate-limit-exceeded",
	Title:  "Rate limit exceeded",
	Status: 429,
	Detail: "Too many requests have been made",
}

var AccountLookupUnavailableError = Details{
	Type:   "vetchium-problem-details/account-lookup-unavailable",
	Title:  "Account lookup unavailable",
	Status: 503,
	Detail: "Accounts cannot be looked up now. Try again later.",
}

var SignupCountryNotAvailableError = Details{
	Type:   "vetchium-problem-details/signup-country-not-available",
	Title:  "Signup country not available",
	Status: 403,
	Detail: "This location does not accept signup for that country. Choose another location.",
}

var InvalidPaginationKeyError = Details{
	Type:   "vetchium-problem-details/invalid-pagination-key",
	Title:  "Invalid pagination key",
	Status: 400,
	Detail: "Pagination key is invalid for this request",
}

var IdempotencyKeyConflictError = Details{
	Type:   "vetchium-problem-details/idempotency-key-conflict",
	Title:  "Idempotency key conflict",
	Status: 409,
	Detail: "The idempotency key was already used for a different request",
}
