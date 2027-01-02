import { useQuery } from "@tanstack/react-query";
import { Spin, theme } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { usePreferences } from "../../app/PreferencesContext";
import { CodeBlock } from "./CodeBlock";
import { mermaidMayRender, svgSize } from "./markdown";

/** A `mermaid` block drawn as an image, which runs no script and loads nothing
 * (ART-MD-005). A diagram that does not parse shows its source (ART-MD-006). */
export function MermaidDiagram({ source }: { source: string }) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const { themeMode } = usePreferences();
  const [broken, setBroken] = useState<string>();
  const colors = {
    background: token.colorBgContainer,
    primaryColor: token.colorFillSecondary,
    primaryTextColor: token.colorText,
    primaryBorderColor: token.colorPrimary,
    secondaryColor: token.colorFillTertiary,
    tertiaryColor: token.colorFillQuaternary,
    lineColor: token.colorTextSecondary,
    textColor: token.colorText,
  };
  const allowed = mermaidMayRender(source);
  const svg = useQuery({
    queryKey: ["article-diagram", source, colors],
    queryFn: async () => {
      const { renderDiagram } = await import("./mermaidRender");
      return renderDiagram(source, {
        themeVariables: { ...colors, fontSize: `${token.fontSize}px` },
        darkMode: themeMode === "dark",
      });
    },
    enabled: allowed,
    retry: false,
    staleTime: Number.POSITIVE_INFINITY,
  });
  const text = (
    <CodeBlock text={source}>
      <code>{source}</code>
    </CodeBlock>
  );
  if (!allowed || svg.isError) return text;
  if (!svg.data) return <Spin />;
  const size = svgSize(svg.data);
  const url = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg.data)}`;
  if (!size || broken === url) return text;
  return (
    <div className="article-scroll">
      <img
        alt={t("articles.diagram")}
        height={size.height}
        onError={() => setBroken(url)}
        src={url}
        width={size.width}
      />
    </div>
  );
}
