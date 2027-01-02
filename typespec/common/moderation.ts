/** The codes a reporter can use: all but `V303` and `V402`. */
export const moderationReportReasonCodes = [
  "V101",
  "V102",
  "V103",
  "V104",
  "V201",
  "V202",
  "V203",
  "V204",
  "V205",
  "V301",
  "V302",
  "V401",
  "V403",
  "V901",
] as const;
export type ModerationReportReasonCode =
  (typeof moderationReportReasonCodes)[number];

/** The codes an administrator can decide with, by group (MOD-RSN-001). Every
 * tenant uses the same codes; none is renamed, reused, or removed. */
export const moderationDecisionReasonCodes = [
  "V101",
  "V102",
  "V103",
  "V104",
  "V201",
  "V202",
  "V203",
  "V204",
  "V205",
  "V301",
  "V302",
  "V303",
  "V401",
  "V402",
  "V403",
  "V901",
] as const;
export type ModerationDecisionReasonCode =
  (typeof moderationDecisionReasonCodes)[number];

/** Extensible on responses: a portal shows a code it does not know as the raw
 * value (MOD-RSN-004). */
export type ModerationReasonCode = string;

export const ModerationReasonOther = "V901" as const;

export function isModerationReasonCodeForm(value: unknown): boolean {
  return typeof value === "string" && /^V[0-9]{3}$/.test(value);
}

export function isModerationReportReasonCode(
  value: unknown,
): value is ModerationReportReasonCode {
  return (moderationReportReasonCodes as readonly unknown[]).includes(value);
}

export function isModerationDecisionReasonCode(
  value: unknown,
): value is ModerationDecisionReasonCode {
  return (moderationDecisionReasonCodes as readonly unknown[]).includes(value);
}

export const moderationReasonGroups = [
  "spam_and_deception",
  "harm_to_people",
  "platform_rules",
  "legal",
  "other",
] as const;
export type ModerationReasonGroup = (typeof moderationReasonGroups)[number];

const groupsByDigit: Readonly<Record<string, ModerationReasonGroup>> = {
  "1": "spam_and_deception",
  "2": "harm_to_people",
  "3": "platform_rules",
  "4": "legal",
  "9": "other",
};

/** Undefined for a code of a group this version does not know. */
export function moderationReasonGroup(
  code: ModerationReasonCode,
): ModerationReasonGroup | undefined {
  return isModerationReasonCodeForm(code)
    ? groupsByDigit[code.charAt(1)]
    : undefined;
}

export const moderationTargetTypes = [
  "post",
  "reply",
  "article",
  "opening",
  "hub_user",
  "org",
] as const;
export type ModerationTargetType = (typeof moderationTargetTypes)[number];

export function isModerationTargetType(
  value: unknown,
): value is ModerationTargetType {
  return (moderationTargetTypes as readonly unknown[]).includes(value);
}

export const maxModerationReportNoteLength = 1000;
export const maxModerationAuthorTextLength = 1000;
export const maxModerationInternalNoteLength = 2000;

export type ModerationReportNote = string;
export type ModerationAuthorText = string;
export type ModerationInternalNote = string;

export function isModerationReportNote(value: string): boolean {
  return isModerationText(value, maxModerationReportNoteLength);
}

export function isModerationAuthorText(value: string): boolean {
  return isModerationText(value, maxModerationAuthorTextLength);
}

export function isModerationInternalNote(value: string): boolean {
  return isModerationText(value, maxModerationInternalNoteLength);
}

/** Trimmed text of 1 to `max` code points, without U+0000, which PostgreSQL
 * text cannot hold. */
function isModerationText(value: string, max: number): boolean {
  const text = value.trim();
  const length = [...text].length;
  return length >= 1 && length <= max && !text.includes("\u0000");
}

/** What the author of hidden content, or a suspended account, is told
 * (MOD-PST-006). */
export interface ModerationLabel {
  reason_code: ModerationReasonCode;
  author_text?: ModerationAuthorText;
  decided_at: string;
}
