import { CommentOutlined } from "@ant-design/icons";
import { Button, Tooltip } from "antd";
import { useTranslation } from "react-i18next";

/**
 * The reply icon of a post card. It moves the reader to the reply field, so
 * the words stay the focus (PST-UI-027).
 */
export function ReplyButton({
  disabledReason,
  onReply,
}: {
  /** Why replying is not possible; the icon stays, disabled, with this tooltip. */
  disabledReason?: string;
  onReply: () => void;
}) {
  const { t } = useTranslation();
  const label = t("posts.reply.button");
  return (
    <Tooltip title={disabledReason ?? label}>
      <span>
        <Button
          type="text"
          size="small"
          icon={<CommentOutlined />}
          aria-label={label}
          disabled={disabledReason !== undefined}
          onClick={onReply}
        />
      </span>
    </Tooltip>
  );
}
