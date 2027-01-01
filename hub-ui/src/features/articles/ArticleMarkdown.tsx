import { Spin } from "antd";
import { lazy, Suspense } from "react";
import type { ArticleImage } from "typespec/hub/articles/articles";

export interface ArticleMarkdownProps {
  source: string;
  /** The active images that the text names, with signed URLs (ART-IMG-007). */
  images: ArticleImage[];
  /** Keeps the footnote IDs of two texts apart, such as the Article's ID. */
  idPrefix: string;
  onImageError?: () => void;
}

// The Markdown libraries load with the first Article text, so no other page
// carries them.
const Content = lazy(() => import("./ArticleMarkdownContent"));

export function ArticleMarkdown(props: ArticleMarkdownProps) {
  return (
    <Suspense fallback={<Spin />}>
      <Content {...props} />
    </Suspense>
  );
}
