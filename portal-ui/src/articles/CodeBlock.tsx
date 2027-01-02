import { Flex, Typography, theme } from "antd";
import type { ReactNode } from "react";

export function CodeBlock({
  text,
  children,
}: {
  text: string;
  children: ReactNode;
}) {
  const { token } = theme.useToken();
  return (
    <div
      className="article-code"
      style={{
        background: token.colorFillQuaternary,
        border: `1px solid ${token.colorBorderSecondary}`,
        borderRadius: token.borderRadiusLG,
      }}
    >
      <Flex justify="end" style={{ paddingInline: token.paddingXS }}>
        <Typography.Text copyable={{ text }} />
      </Flex>
      <pre>{children}</pre>
    </div>
  );
}
