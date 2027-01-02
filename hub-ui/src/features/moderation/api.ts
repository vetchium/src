import type { IdempotencyKey } from "typespec/common/idempotency";
import type { ReportRequest } from "typespec/hub/moderation/moderation";
import { apiRequest } from "../../api/client";

export function reportContent(
  body: ReportRequest,
  idempotencyKey: IdempotencyKey,
) {
  return apiRequest<void>("/api/hub/moderation/report", {
    body,
    idempotencyKey,
  });
}
