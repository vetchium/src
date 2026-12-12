import { ExportOutlined } from "@ant-design/icons";
import { Tooltip, theme } from "antd";
import { useTranslation } from "react-i18next";

/**
 * The only link to a post page on a card: a small icon beside the time that
 * opens the page in a new tab (PST-UI-031). The time itself is plain text.
 * `opener` makes the browser copy session storage into the new tab, which
 * holds a sign-in without "Remember me"; the target is this portal's own
 * page, so the opener reference exposes nothing.
 */
export function OpenPostInNewTab({ path }: { path: string }) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const label = t("posts.openInNewTab");
  return (
    <Tooltip title={label}>
      <a
        href={path}
        target="_blank"
        rel="noopener opener"
        aria-label={label}
        style={{
          color: token.colorTextSecondary,
          fontSize: token.fontSizeSM,
        }}
      >
        <ExportOutlined />
      </a>
    </Tooltip>
  );
}
