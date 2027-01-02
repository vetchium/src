import { useQuery } from "@tanstack/react-query";
import { theme } from "antd";
import { type CSSProperties, memo, useMemo } from "react";
import Markdown from "react-markdown";
import { ArticleImage, ArticleTextContext } from "./ArticleImage.tsx";
import type { ArticleMarkdownProps } from "./ArticleMarkdown.tsx";
import { CodeBlock } from "./CodeBlock.tsx";
import { MermaidDiagram } from "./MermaidDiagram.tsx";
import { markdownFeatures } from "./markdown.ts";
import { articleMarkdownOptions } from "./options.ts";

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
  labels,
  linksInactive,
}: Pick<
  ArticleMarkdownProps,
  "source" | "idPrefix" | "labels" | "linksInactive"
>) {
  const { token } = theme.useToken();
  const features = useMemo(() => markdownFeatures(source), [source]);
  const katex = useQuery({
    queryKey: ["article-markdown", "katex"],
    queryFn: async () => ({
      plugin: (await import("./katexPlugin.ts")).default,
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
    labels,
    linksInactive,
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
  labels,
  linksInactive,
  onImageError,
}: ArticleMarkdownProps) {
  const { token } = theme.useToken();
  // ART-MD-008: the code colors of articles.css come from the theme's tokens.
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
    () => ({ images, labels, onImageError }),
    [images, labels, onImageError],
  );
  return (
    <ArticleTextContext value={context}>
      <div className="article-markdown" style={colors}>
        <ParsedText
          idPrefix={idPrefix}
          labels={labels}
          linksInactive={linksInactive}
          source={source}
        />
      </div>
    </ArticleTextContext>
  );
}
