import type { Details } from "../details.ts";

export const OrgNotFoundError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-org-not-found",
  title: "Org not found",
  status: 404,
  detail: "The requested Org was not found",
};

export const OpeningNotFoundError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-opening-not-found",
  title: "Opening not found",
  status: 404,
  detail: "The requested Opening was not found",
};

export const OrgUnavailableError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-org-unavailable",
  title: "Org unavailable",
  status: 503,
  detail: "The requested Org is temporarily unavailable",
};

export const RegionUnavailableError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-region-unavailable",
  title: "Region unavailable",
  status: 503,
  detail: "The requested region is temporarily unavailable",
};

export const IdealJobMissingError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-ideal-job-missing",
  title: "Ideal job missing",
  status: 422,
  detail: "Save your ideal job in Preferences to sort by match",
};

export const OpeningHiddenError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-opening-hidden",
  title: "Opening hidden",
  status: 409,
  detail: "Vetchium hid this Opening, so you can only withdraw",
};
