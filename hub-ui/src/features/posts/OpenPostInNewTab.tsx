import { theme } from "antd";
import { useTranslation } from "react-i18next";
import { NewTabLink } from "../../components/common/NewTabLink";

/**
 * The only link to a post page on a card: a small icon beside the time that
 * opens the page in a new tab (PST-UI-031). The time itself is plain text.
 */
export function OpenPostInNewTab({ path }: { path: string }) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const label = t("posts.openInNewTab");
  return (
    <NewTabLink
      href={path}
      label={label}
      tooltip
      style={{
        color: token.colorTextSecondary,
        fontSize: token.fontSizeSM,
      }}
    />
  );
}
