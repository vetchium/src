import "../details.tsp";

namespace Vetchium.Problem;

const HubOrgNotFoundError = #{
  type: "vetchium-problem-details/hub-org-not-found",
  title: "Org not found",
  status: 404,
  detail: "The requested Org was not found",
};
alias HubOrgNotFoundErrorResponse = Response<404, typeof HubOrgNotFoundError>;

const HubOpeningNotFoundError = #{
  type: "vetchium-problem-details/hub-opening-not-found",
  title: "Opening not found",
  status: 404,
  detail: "The requested Opening was not found",
};
alias HubOpeningNotFoundErrorResponse = Response<
  404,
  typeof HubOpeningNotFoundError
>;

const HubOrgUnavailableError = #{
  type: "vetchium-problem-details/hub-org-unavailable",
  title: "Org unavailable",
  status: 503,
  detail: "The requested Org is temporarily unavailable",
};
alias HubOrgUnavailableErrorResponse = Response<
  503,
  typeof HubOrgUnavailableError
>;

const HubRegionUnavailableError = #{
  type: "vetchium-problem-details/hub-region-unavailable",
  title: "Region unavailable",
  status: 503,
  detail: "The requested region is temporarily unavailable",
};
alias HubRegionUnavailableErrorResponse = Response<
  503,
  typeof HubRegionUnavailableError
>;

const HubIdealJobMissingError = #{
  type: "vetchium-problem-details/hub-ideal-job-missing",
  title: "Ideal job missing",
  status: 422,
  detail: "Save your ideal job in Preferences to sort by match",
};
alias HubIdealJobMissingErrorResponse = Response<
  422,
  typeof HubIdealJobMissingError
>;

const HubOpeningHiddenError = #{
  type: "vetchium-problem-details/hub-opening-hidden",
  title: "Opening hidden",
  status: 409,
  detail: "Vetchium hid this Opening, so you can only withdraw",
};
alias HubOpeningHiddenErrorResponse = Response<
  409,
  typeof HubOpeningHiddenError
>;
