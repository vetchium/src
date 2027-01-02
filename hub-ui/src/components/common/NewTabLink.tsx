import { ExportOutlined } from "@ant-design/icons";
import { Tooltip } from "antd";
import type { CSSProperties, ReactNode } from "react";

/**
 * A link to a page of this portal that opens in a new tab, with the icon that
 * says so. `opener` makes the browser copy session storage into the new tab,
 * which holds a sign-in without "Remember me"; `noopener` would open the tab
 * signed out. The target is this portal's own page, so the opener reference
 * exposes nothing. The icon is decoration; `label` names the link.
 * `tooltip` wraps the anchor itself, which takes the tooltip's hover, focus,
 * and ref.
 */
export function NewTabLink({
  href,
  label,
  tooltip = false,
  style,
  children,
}: {
  href: string;
  label: string;
  tooltip?: boolean;
  style?: CSSProperties;
  children?: ReactNode;
}) {
  const link = (
    <a
      href={href}
      // biome-ignore lint/security/noBlankTarget: opener copies session storage into the new tab; the target is this portal's own page
      target="_blank"
      rel="opener"
      aria-label={label}
      style={style}
    >
      {children}
      <ExportOutlined aria-hidden />
    </a>
  );
  return tooltip ? (
    <Tooltip title={label} trigger={["hover", "focus"]}>
      {link}
    </Tooltip>
  ) : (
    link
  );
}
