import { theme } from "antd";
import type { ReactNode } from "react";
import { Link } from "react-router";

/** A link in secondary text: byline details must not compete with the words. */
export function QuietLink({
  to,
  children,
}: {
  to: string;
  children: ReactNode;
}) {
  const { token } = theme.useToken();
  return (
    <Link to={to} style={{ color: token.colorTextSecondary }}>
      {children}
    </Link>
  );
}
