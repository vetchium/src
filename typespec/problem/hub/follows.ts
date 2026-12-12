import type { Details } from "../details.ts";

export const HubFollowRefusedError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-follow-refused",
  title: "You can't follow this user",
  status: 403,
  detail: "This user does not accept your follow",
};

export const HubFollowBlockedByYouError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-follow-blocked-by-you",
  title: "You blocked this user",
  status: 409,
  detail: "Unblock this user before you follow them",
};

export const HubFollowConflictError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-follow-conflict",
  title: "Follow changed",
  status: 409,
  detail: "Your follow changed while this request ran. Try again",
};

export const HubFollowLimitReachedError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-follow-limit-reached",
  title: "Follow limit reached",
  status: 429,
  detail: "You follow the most users allowed, or followed too many today",
};

/** The follow limit the caller reached (PST-FOL-004). */
export type HubFollowLimit = "following" | "daily";

export interface HubFollowLimitReachedDetails extends Details {
  type: "vetchium-problem-details/hub-follow-limit-reached";
  limit: HubFollowLimit;
}

export function isHubFollowLimitReachedProblem(
  value: unknown,
): value is HubFollowLimitReachedDetails {
  const limit = (value as { limit?: unknown } | null)?.limit;
  return (
    typeof value === "object" &&
    value !== null &&
    (value as { type?: unknown }).type === HubFollowLimitReachedError.type &&
    (limit === "following" || limit === "daily")
  );
}

export const HubFollowUnavailableError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-follow-unavailable",
  title: "Follow unavailable",
  status: 503,
  detail: "The region of this user did not answer. Try again later",
};

export const HubUserSearchUnavailableError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-user-search-unavailable",
  title: "The region did not answer",
  status: 503,
  detail: "The region you searched did not answer. Try again later",
};
