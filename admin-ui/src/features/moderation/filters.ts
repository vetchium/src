import {
  caseStates,
  type ListModerationCasesRequest,
  moderationStatuses,
  type Status,
} from "typespec/admin/moderation/moderation";
import {
  isModerationReasonCodeForm,
  isModerationTargetType,
  type ModerationReasonCode,
  type ModerationTargetType,
} from "typespec/common/moderation";

/** The queue opens on the open cases. */
export type StateFilter = (typeof caseStates)[number] | "all";

export interface CaseFilters {
  state: StateFilter;
  type?: ModerationTargetType;
  status?: Status;
  reason?: ModerationReasonCode;
}

/** The filters that the URL holds. A value the API would refuse is ignored. */
export function readFilters(params: URLSearchParams): CaseFilters {
  const state = params.get("state");
  const type = params.get("type");
  const status = params.get("status");
  const reason = params.get("reason");
  return {
    state:
      state === "all" || caseStates.some((value) => value === state)
        ? (state as StateFilter)
        : "open",
    ...(isModerationTargetType(type) && { type }),
    ...(moderationStatuses.some((value) => value === status) && {
      status: status as Status,
    }),
    ...(reason !== null && isModerationReasonCodeForm(reason) && { reason }),
  };
}

/** The URL of the filters, which leaves out the defaults. A changed filter
 * starts at the first page. */
export function filterSearch(filters: CaseFilters): string {
  const params = new URLSearchParams();
  if (filters.state !== "open") params.set("state", filters.state);
  if (filters.type) params.set("type", filters.type);
  if (filters.status) params.set("status", filters.status);
  if (filters.reason) params.set("reason", filters.reason);
  const search = params.toString();
  return search === "" ? "" : `?${search}`;
}

export function listRequest(
  filters: CaseFilters,
  paginationKey: string | undefined,
): ListModerationCasesRequest {
  return {
    ...(filters.state !== "all" && { state: filters.state }),
    ...(filters.type && { target_type: filters.type }),
    ...(filters.status && { status: filters.status }),
    ...(filters.reason && { reason_code: filters.reason }),
    ...(paginationKey && { pagination_key: paginationKey }),
  };
}
