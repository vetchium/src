import type { ReasonNames } from "@vetchium/portal-ui/moderation";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import type { ModerationCase } from "typespec/admin/moderation/moderation";

export function useReasonNames(): ReasonNames {
  const { t } = useTranslation();
  return useMemo(
    () => ({
      code: (code) =>
        t(`moderation.reasons.${code}`, { defaultValue: "" }) || undefined,
      group: (group) => t(`moderation.reasonGroups.${group}`),
    }),
    [t],
  );
}

/** What names the item or account of a case: its title or first words, and
 * else whose it is. Empty when nothing is left to name it by. */
export function targetName(value: ModerationCase): string {
  const { title, excerpt, handle, domain } = value.target;
  return title ?? excerpt ?? (handle ? `@${handle}` : (domain ?? ""));
}

/** Whose item it is, when the name does not already say it. */
export function targetOwner(value: ModerationCase): string | undefined {
  const { title, excerpt, handle, domain } = value.target;
  if (title === undefined && excerpt === undefined) return undefined;
  return handle ? `@${handle}` : domain;
}
