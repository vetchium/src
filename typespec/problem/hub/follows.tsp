import "../details.tsp";

namespace Vetchium.Problem;

const HubFollowRefusedError = #{
  type: "vetchium-problem-details/hub-follow-refused",
  title: "You can't follow this user",
  status: 403,
  detail: "This user does not accept your follow",
};
alias HubFollowRefusedErrorResponse = Response<
  403,
  typeof HubFollowRefusedError
>;

const HubFollowBlockedByYouError = #{
  type: "vetchium-problem-details/hub-follow-blocked-by-you",
  title: "You blocked this user",
  status: 409,
  detail: "Unblock this user before you follow them",
};
alias HubFollowBlockedByYouErrorResponse = Response<
  409,
  typeof HubFollowBlockedByYouError
>;

const HubFollowConflictError = #{
  type: "vetchium-problem-details/hub-follow-conflict",
  title: "Follow changed",
  status: 409,
  detail: "Your follow changed while this request ran. Try again",
};
alias HubFollowConflictErrorResponse = Response<
  409,
  typeof HubFollowConflictError
>;

const HubFollowLimitReachedError = #{
  type: "vetchium-problem-details/hub-follow-limit-reached",
  title: "Follow limit reached",
  status: 429,
  detail: "You follow the most users allowed, or followed too many today",
};

/** Which follow limit the caller reached (PST-FOL-004). */
enum HubFollowLimit {
  /** 5,000 users followed, pending or not. */
  following,

  /** 200 follows in the last 24 hours. */
  daily,
}

model HubFollowLimitReachedDetails {
  type: "vetchium-problem-details/hub-follow-limit-reached";
  title: "Follow limit reached";
  status: 429;
  detail: "You follow the most users allowed, or followed too many today";

  /** The limit the request ran into. */
  limit: HubFollowLimit;

  instance?: string;
}
alias HubFollowLimitReachedErrorResponse = Response<
  429,
  HubFollowLimitReachedDetails
>;

const HubFollowUnavailableError = #{
  type: "vetchium-problem-details/hub-follow-unavailable",
  title: "Follow unavailable",
  status: 503,
  detail: "The region of this user did not answer. Try again later",
};
alias HubFollowUnavailableErrorResponse = Response<
  503,
  typeof HubFollowUnavailableError
>;

const HubUserSearchUnavailableError = #{
  type: "vetchium-problem-details/hub-user-search-unavailable",
  title: "The region did not answer",
  status: 503,
  detail: "The region you searched did not answer. Try again later",
};
alias HubUserSearchUnavailableErrorResponse = Response<
  503,
  typeof HubUserSearchUnavailableError
>;
