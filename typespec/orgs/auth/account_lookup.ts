import type { TenantID } from "../../directory/directory.ts";
import { isOrgDomain, normalizeOrgDomain, type OrgDomain } from "../types.ts";

export interface FindOrgRequest {
  domain: OrgDomain;
}

export function normalizeFindOrgRequest(
  request: FindOrgRequest,
): FindOrgRequest {
  return { ...request, domain: normalizeOrgDomain(request.domain) };
}

export function validateFindOrgRequest(request: FindOrgRequest): string[] {
  return isOrgDomain(normalizeOrgDomain(request.domain)) ? [] : ["domain"];
}

export interface FindOrgResponse {
  tenant_id: TenantID;
}
