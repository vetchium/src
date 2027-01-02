import {
  isModerationReportNote,
  isModerationReportReasonCode,
  isModerationTargetType,
  ModerationReasonOther,
  type ModerationReportNote,
  type ModerationReportReasonCode,
} from "../../common/moderation.ts";
import {
  isOrgDomain,
  normalizeOrgDomain,
  type OrgDomain,
} from "../../orgs/types.ts";
import type { OpeningNumber } from "../openings/public.ts";
import { isPostID, type PostID } from "../posts/posts.ts";
import { isProfileAddress, type ProfileAddress } from "../profile/public.ts";

export type PostReportTarget = {
  type: "post";
  owner: ProfileAddress;
  post_id: PostID;
};
export type ArticleReportTarget = {
  type: "article";
  owner: ProfileAddress;
  post_id: PostID;
};
/** `owner` is the owner of the post the reply is on. */
export type ReplyReportTarget = {
  type: "reply";
  owner: ProfileAddress;
  post_id: PostID;
  reply_id: PostID;
};
export type OpeningReportTarget = {
  type: "opening";
  domain: OrgDomain;
  opening_number: OpeningNumber;
};
export type HubUserReportTarget = {
  type: "hub_user";
  address: ProfileAddress;
};
export type OrgReportTarget = { type: "org"; domain: OrgDomain };

/** The browser address of the reported item (MOD-REP-002). */
export type ReportTarget =
  | PostReportTarget
  | ReplyReportTarget
  | ArticleReportTarget
  | OpeningReportTarget
  | HubUserReportTarget
  | OrgReportTarget;

export function normalizeReportTarget(target: ReportTarget): ReportTarget {
  switch (target.type) {
    case "post":
    case "article":
    case "reply":
      return { ...target, owner: target.owner.trim() };
    case "hub_user":
      return { ...target, address: target.address.trim() };
    case "opening":
    case "org":
      return { ...target, domain: normalizeOrgDomain(target.domain) };
  }
}

const targetMembers = [
  "owner",
  "post_id",
  "reply_id",
  "domain",
  "opening_number",
  "address",
] as const;
type TargetMember = (typeof targetMembers)[number];

const memberChecks: Record<TargetMember, (value: unknown) => boolean> = {
  owner: (value) => typeof value === "string" && isProfileAddress(value),
  post_id: (value) => typeof value === "string" && isPostID(value),
  reply_id: (value) => typeof value === "string" && isPostID(value),
  domain: (value) => typeof value === "string" && isOrgDomain(value),
  opening_number: (value) => Number.isInteger(value) && (value as number) >= 1,
  address: (value) => typeof value === "string" && isProfileAddress(value),
};

const membersByType = {
  post: ["owner", "post_id"],
  article: ["owner", "post_id"],
  reply: ["owner", "post_id", "reply_id"],
  opening: ["domain", "opening_number"],
  hub_user: ["address"],
  org: ["domain"],
} as const satisfies Record<ReportTarget["type"], readonly TargetMember[]>;

/** Names the invalid members as `target.<member>`: a member the type needs and
 * lacks or holds badly, and a member it does not have. */
export function validateReportTarget(target: ReportTarget): string[] {
  const values = target as unknown as Record<string, unknown>;
  if (!isModerationTargetType(values.type)) return ["target.type"];
  const wanted: readonly TargetMember[] = membersByType[values.type];
  const fields: string[] = [];
  for (const member of targetMembers) {
    const value = values[member];
    const invalid = wanted.includes(member)
      ? !memberChecks[member](value)
      : value !== undefined;
    if (invalid) fields.push(`target.${member}`);
  }
  return fields;
}

/** The `Idempotency-Key` header travels beside this body. */
export interface ReportRequest {
  target: ReportTarget;
  reason_code: ModerationReportReasonCode;
  /** Required with `V901` (MOD-RSN-003). */
  note?: ModerationReportNote;
}

export function normalizeReportRequest(request: ReportRequest): ReportRequest {
  const normalized = {
    ...request,
    target: normalizeReportTarget(request.target),
  };
  return request.note === undefined
    ? normalized
    : { ...normalized, note: request.note.trim() };
}

export function validateReportRequest(request: ReportRequest): string[] {
  const fields = validateReportTarget(request.target);
  if (!isModerationReportReasonCode(request.reason_code)) {
    fields.push("reason_code");
  }
  if (
    request.note === undefined
      ? request.reason_code === ModerationReasonOther
      : !isModerationReportNote(request.note)
  ) {
    fields.push("note");
  }
  return fields;
}
