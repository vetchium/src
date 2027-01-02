import "../details.tsp";

namespace Vetchium.Problem;

const HubReportTargetNotFoundError = #{
  type: "vetchium-problem-details/hub-report-target-not-found",
  title: "Report target not found",
  status: 404,
  detail: "Nothing you can read is at that address",
};
alias HubReportTargetNotFoundErrorResponse = Response<
  404,
  typeof HubReportTargetNotFoundError
>;

const HubReportOwnTargetError = #{
  type: "vetchium-problem-details/hub-report-own-target",
  title: "You can't report your own item",
  status: 422,
  detail: "Report an item that someone else owns",
};
alias HubReportOwnTargetErrorResponse = Response<
  422,
  typeof HubReportOwnTargetError
>;

const HubReportLimitReachedError = #{
  type: "vetchium-problem-details/hub-report-limit-reached",
  title: "Report limit reached",
  status: 429,
  detail: "You reached your limit of reports for today",
};
alias HubReportLimitReachedErrorResponse = Response<
  429,
  typeof HubReportLimitReachedError
>;

const HubReportUnavailableError = #{
  type: "vetchium-problem-details/hub-report-unavailable",
  title: "Report unavailable",
  status: 503,
  detail: "The region that holds the item did not answer. Try again later",
};
alias HubReportUnavailableErrorResponse = Response<
  503,
  typeof HubReportUnavailableError
>;

const HubContentHiddenError = #{
  type: "vetchium-problem-details/hub-content-hidden",
  title: "Content hidden",
  status: 409,
  detail: "Vetchium hid this content, so you cannot change it",
};
alias HubContentHiddenErrorResponse = Response<
  409,
  typeof HubContentHiddenError
>;
