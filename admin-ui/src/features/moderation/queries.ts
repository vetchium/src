import { useQuery } from "@tanstack/react-query";
import { inboxRefresh } from "@vetchium/portal-ui/inbox";
import type {
  GetModerationCaseRequest,
  ListModerationCasesRequest,
} from "typespec/admin/moderation/moderation";
import {
  countModerationCases,
  getModerationCase,
  listModerationCases,
} from "./api";

/** The counts, lists, and cases: a decision changes all of them. */
export const moderationQueryKey = ["admin", "moderation"] as const;

export function useCaseCountsQuery(enabled: boolean) {
  return useQuery({
    queryKey: [...moderationQueryKey, "counts"],
    queryFn: countModerationCases,
    enabled,
    ...inboxRefresh,
  });
}

export function useCasesQuery(
  request: ListModerationCasesRequest,
  enabled: boolean,
) {
  return useQuery({
    queryKey: [...moderationQueryKey, "list", request],
    queryFn: () => listModerationCases(request),
    enabled,
    staleTime: 0,
    placeholderData: (previous) => previous,
  });
}

export function useCaseQuery(
  request: GetModerationCaseRequest,
  enabled: boolean,
) {
  return useQuery({
    queryKey: [...moderationQueryKey, "case", request],
    queryFn: () => getModerationCase(request),
    enabled,
    staleTime: 0,
    // The next page of reports keeps the case on screen while it loads.
    placeholderData: (previous) =>
      previous?.case_id === request.case_id ? previous : undefined,
  });
}
