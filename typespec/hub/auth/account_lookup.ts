import type { EmailAddress } from "../../common/common.ts";
import { isEmailAddress, normalizeEmailAddress } from "../../common/common.ts";
import type { TenantID } from "../../directory/directory.ts";

export interface FindHubAccountRequest {
  email_address: EmailAddress;
}

export function normalizeFindHubAccountRequest(
  request: FindHubAccountRequest,
): FindHubAccountRequest {
  return {
    ...request,
    email_address: normalizeEmailAddress(request.email_address),
  };
}

export function validateFindHubAccountRequest(
  request: FindHubAccountRequest,
): string[] {
  return isEmailAddress(normalizeEmailAddress(request.email_address))
    ? []
    : ["email_address"];
}

export interface FindHubAccountResponse {
  tenant_id: TenantID;
}
