import {
  type ModerationReasonCode,
  type ModerationReasonGroup,
  moderationReasonGroup,
  moderationReasonGroups,
} from "typespec/common/moderation";

export interface ReasonGroupCodes {
  group: ModerationReasonGroup;
  codes: ModerationReasonCode[];
}

/** The codes under their groups, in the order of the groups (MOD-RSN-001). A
 * group without a code of the list is left out. */
export function reasonsByGroup(
  codes: readonly ModerationReasonCode[],
): ReasonGroupCodes[] {
  return moderationReasonGroups
    .map((group) => ({
      group,
      codes: codes.filter((code) => moderationReasonGroup(code) === group),
    }))
    .filter((entry) => entry.codes.length > 0);
}

/** A code with its translated name. A code the portal has no name for shows
 * alone (MOD-RSN-004). */
export function reasonText(code: ModerationReasonCode, name?: string): string {
  return name ? `${code} · ${name}` : code;
}
