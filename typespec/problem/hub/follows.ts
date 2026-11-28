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

export const HubFollowUnavailableError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-follow-unavailable",
  title: "Follow unavailable",
  status: 503,
  detail: "The region of this user did not answer. Try again later",
};
