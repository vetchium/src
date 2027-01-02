import type { ReasonNames } from "@vetchium/portal-ui/moderation";
import { useTranslation } from "react-i18next";

export function useReasonNames(): ReasonNames {
  const { t, i18n } = useTranslation();
  return {
    code: (code) => {
      const key = `moderation.reasons.${code}`;
      return i18n.exists(key) ? t(key) : undefined;
    },
    group: (group) => t(`moderation.reasonGroups.${group}`),
  };
}
