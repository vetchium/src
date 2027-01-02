import type {
  CountModerationCasesResponse,
  DismissModerationReportsRequest,
  GetModerationCaseRequest,
  GetModerationCaseResponse,
  ListModerationCasesRequest,
  ListModerationCasesResponse,
  ModerationCase,
  ModerationDecisionRequest,
  ModerationReversalRequest,
  OpenModerationCaseRequest,
} from "typespec/admin/moderation/moderation";
import { requestJson, requestVoid } from "../../api/client";

function post<Response>(path: string, body: object): Promise<Response> {
  return requestJson(path, { method: "POST", body: JSON.stringify(body) });
}

const decide = (path: string, body: object) =>
  requestVoid(path, { method: "POST", body: JSON.stringify(body) });

export const listModerationCases = (request: ListModerationCasesRequest) =>
  post<ListModerationCasesResponse>("/admin/list-moderation-cases", request);

export const countModerationCases = () =>
  post<CountModerationCasesResponse>("/admin/count-moderation-cases", {});

export const getModerationCase = (request: GetModerationCaseRequest) =>
  post<GetModerationCaseResponse>("/admin/get-moderation-case", request);

export const openModerationCase = (request: OpenModerationCaseRequest) =>
  post<ModerationCase>("/admin/open-moderation-case", request);

export const dismissReports = (request: DismissModerationReportsRequest) =>
  decide("/admin/dismiss-moderation-reports", request);

export const hideContent = (request: ModerationDecisionRequest) =>
  decide("/admin/hide-content", request);

export const restoreContent = (request: ModerationReversalRequest) =>
  decide("/admin/restore-content", request);

export const deleteContent = (request: ModerationDecisionRequest) =>
  decide("/admin/delete-content", request);

export const suspendAccount = (request: ModerationDecisionRequest) =>
  decide("/admin/suspend-account", request);

export const reinstateAccount = (request: ModerationReversalRequest) =>
  decide("/admin/reinstate-account", request);
