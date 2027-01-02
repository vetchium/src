import type { Details } from "../details.ts";

export const ReportTargetNotFoundError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-report-target-not-found",
  title: "Report target not found",
  status: 404,
  detail: "Nothing you can read is at that address",
};

export const ReportOwnTargetError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-report-own-target",
  title: "You can't report your own item",
  status: 422,
  detail: "Report an item that someone else owns",
};

export const ReportLimitReachedError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-report-limit-reached",
  title: "Report limit reached",
  status: 429,
  detail: "You reached your limit of reports for today",
};

export const ReportUnavailableError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-report-unavailable",
  title: "Report unavailable",
  status: 503,
  detail: "The region that holds the item did not answer. Try again later",
};

export const ContentHiddenError: Readonly<Details> = {
  type: "vetchium-problem-details/hub-content-hidden",
  title: "Content hidden",
  status: 409,
  detail: "Vetchium hid this content, so you cannot change it",
};
