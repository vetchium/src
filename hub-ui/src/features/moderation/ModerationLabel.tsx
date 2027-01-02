import { reasonText } from "@vetchium/portal-ui/moderation";
import { Alert, Flex, Typography } from "antd";
import { useTranslation } from "react-i18next";
import type {
  ModerationAuthorText,
  ModerationReasonCode,
} from "typespec/common/moderation";
import { useReasonNames } from "./reasons";

/** Why Vetchium hid an item of the viewer, or suspended their account
 * (MOD-UI-002, MOD-UI-007). */
export function ModerationLabel({
  reasonCode,
  authorText,
  title,
}: {
  reasonCode: ModerationReasonCode;
  authorText?: ModerationAuthorText;
  /** Without one, the label says that the item is hidden. */
  title?: string;
}) {
  const { t } = useTranslation();
  const names = useReasonNames();
  return (
    <Alert
      type="warning"
      showIcon
      title={title ?? t("moderation.hidden")}
      description={
        <Flex vertical style={{ overflowWrap: "anywhere" }}>
          <span>{reasonText(reasonCode, names.code(reasonCode))}</span>
          {authorText ? (
            <Typography.Text style={{ whiteSpace: "pre-wrap" }}>
              {authorText}
            </Typography.Text>
          ) : null}
        </Flex>
      }
    />
  );
}
