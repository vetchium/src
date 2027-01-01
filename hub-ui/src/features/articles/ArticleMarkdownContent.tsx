import { useQuery } from "@tanstack/react-query";
import { theme } from "antd";
import { type CSSProperties, memo, useMemo } from "react";
import { useTranslation } from "react-i18next";
import Markdown from "react-markdown";
import { ArticleImage, ArticleImagesContext } from "./ArticleImage";
import type { ArticleMarkdownProps } from "./ArticleMarkdown";
import { CodeBlock } from "./CodeBlock";
import { MermaidDiagram } from "./MermaidDiagram";
import { markdownFeatures } from "./markdown";
import { articleMarkdownOptions } from "./options";

const parts = {
  image: ArticleImage,
  code: CodeBlock,
  diagram: MermaidDiagram,
};

// A library loads once and stays.
const forever = {
  staleTime: Number.POSITIVE_INFINITY,
  gcTime: Number.POSITIVE_INFINITY,
};

// A renewed image URL or a new callback must not parse a long text again.
const ParsedText = memo(function ParsedText({
  source,
  idPrefix,
}: {
  source: string;
  idPrefix: string;
}) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const features = useMemo(() => markdownFeatures(source), [source]);
  const katex = useQuery({
    queryKey: ["article-markdown", "katex"],
    queryFn: async () => ({
      plugin: (await import("./katexPlugin")).default,
    }),
    enabled: features.math,
    ...forever,
  });
  const highlight = useQuery({
    queryKey: ["article-markdown", "highlight"],
    queryFn: async () => ({
      plugin: (await import("rehype-highlight")).default,
    }),
    enabled: features.code,
    ...forever,
  });
  const options = articleMarkdownOptions({
    idPrefix,
    parts,
    labels: {
      footnotes: t("articles.footnotes"),
      footnoteBack: (reference) => t("articles.footnoteBack", { reference }),
      taskDone: t("articles.taskDone"),
      taskOpen: t("articles.taskOpen"),
    },
    katex: features.math ? (katex.data?.plugin as never) : undefined,
    highlight: features.code ? (highlight.data?.plugin as never) : undefined,
    errorColor: token.colorError,
  });
  return <Markdown {...options}>{source}</Markdown>;
});

export default function ArticleMarkdownContent({
  source,
  images,
  idPrefix,
  onImageError,
}: ArticleMarkdownProps) {
  const { token } = theme.useToken();
  // ART-MD-008: the code colors of styles.css come from the theme's tokens.
  const colors = {
    "--article-muted": token.colorTextSecondary,
    "--article-keyword": token.colorPrimaryText,
    "--article-string": token.colorSuccessText,
    "--article-number": token.colorWarningText,
    "--article-name": token.colorInfoText,
    "--article-removed": token.colorErrorText,
    "--article-border": token.colorBorderSecondary,
    color: token.colorText,
  } as CSSProperties;
  const context = useMemo(
    () => ({ images, onImageError }),
    [images, onImageError],
  );
  return (
    <ArticleImagesContext value={context}>
      <div className="article-markdown" style={colors}>
        <ParsedText idPrefix={idPrefix} source={source} />
      </div>
    </ArticleImagesContext>
  );
}
