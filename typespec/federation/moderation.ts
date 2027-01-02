import {
  type CountryShardID,
  isCountryShardID,
} from "../directory/directory.ts";
import {
  normalizeReportRequest,
  type ReportRequest,
  validateReportRequest,
} from "../hub/moderation/moderation.ts";
import { isPostID, type PostID } from "../hub/posts/posts.ts";
import {
  type HubHandle,
  type HubUserDID,
  isHubHandle,
  isHubUserDID,
} from "../hub/types.ts";
import type { CommandKind } from "./commands.ts";
import type { AggregateType, EventKind } from "./events.ts";

/** The command the reporter's home tenant sends to the tenant that holds the
 * target (MOD-REP-006). */
export const HubReportSubmitKind: CommandKind = "hub-report-submit";

export interface HubReportSubmitPayload extends ReportRequest {
  reporter_hub_user_did: HubUserDID;
  reporter_handle: HubHandle;
}

export function normalizeHubReportSubmitPayload(
  payload: HubReportSubmitPayload,
): HubReportSubmitPayload {
  return { ...payload, ...normalizeReportRequest(payload) };
}

export function validateHubReportSubmitPayload(
  payload: HubReportSubmitPayload,
): string[] {
  const fields = validateReportRequest(payload);
  if (!isHubUserDID(payload.reporter_hub_user_did)) {
    fields.push("reporter_hub_user_did");
  }
  if (!isHubHandle(payload.reporter_handle)) fields.push("reporter_handle");
  return fields;
}

/** The stored `200` body. It tells nothing. */
export type HubReportSubmitResult = Record<string, never>;

/** The post owner's copy of a reply is hidden or restored (MOD-PST-004). */
export const HubReplyModeratedKind: EventKind = "hub-reply-moderated";

export interface HubReplyModeratedPayload {
  post_id: PostID;
  reply_id: PostID;
  hidden: boolean;
  /** The event's origin: the reply author. */
  author_hub_user_did: HubUserDID;
}

export function validateHubReplyModeratedPayload(
  payload: HubReplyModeratedPayload,
): string[] {
  const fields: string[] = [];
  if (!isPostID(payload.post_id)) fields.push("post_id");
  if (!isPostID(payload.reply_id)) fields.push("reply_id");
  if (typeof payload.hidden !== "boolean") fields.push("hidden");
  if (!isHubUserDID(payload.author_hub_user_did)) {
    fields.push("author_hub_user_did");
  }
  return fields;
}

/** Every number learns that a Hub user is suspended or not (MOD-USR-004). */
export const HubAccountModeratedKind: EventKind = "hub-account-moderated";
export const AggregateHubAccountModeration: AggregateType =
  "hub_account_moderation";

export interface HubAccountModeratedPayload {
  hub_user_did: HubUserDID;
  handle: HubHandle;
  /** The user's number. */
  country_shard_id: CountryShardID;
  suspended: boolean;
}

export function validateHubAccountModeratedPayload(
  payload: HubAccountModeratedPayload,
): string[] {
  const fields: string[] = [];
  if (!isHubUserDID(payload.hub_user_did)) fields.push("hub_user_did");
  if (!isHubHandle(payload.handle)) fields.push("handle");
  if (!isCountryShardID(payload.country_shard_id)) {
    fields.push("country_shard_id");
  }
  if (typeof payload.suspended !== "boolean") fields.push("suspended");
  return fields;
}
