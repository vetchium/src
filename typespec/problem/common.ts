import type { Details } from "./details.ts";

export type RetryAfterSeconds = number;

export const RateLimitExceededError: Readonly<Details> = {
  type: "vetchium-problem-details/rate-limit-exceeded",
  title: "Rate limit exceeded",
  status: 429,
  detail: "Too many requests have been made",
};

export const AccountLookupUnavailableError: Readonly<Details> = {
  type: "vetchium-problem-details/account-lookup-unavailable",
  title: "Account lookup unavailable",
  status: 503,
  detail: "Accounts cannot be looked up now. Try again later.",
};

export const SignupCountryNotAvailableError: Readonly<Details> = {
  type: "vetchium-problem-details/signup-country-not-available",
  title: "Signup country not available",
  status: 403,
  detail:
    "This location does not accept signup for that country. Choose another location.",
};

export const InvalidPaginationKeyError: Readonly<Details> = {
  type: "vetchium-problem-details/invalid-pagination-key",
  title: "Invalid pagination key",
  status: 400,
  detail: "Pagination key is invalid for this request",
};

export const IdempotencyKeyConflictError: Readonly<Details> = {
  type: "vetchium-problem-details/idempotency-key-conflict",
  title: "Idempotency key conflict",
  status: 409,
  detail: "The idempotency key was already used for a different request",
};
