import { Typography } from "antd";
import { createContext, useContext } from "react";
import type { ArticleImage as Image } from "typespec/hub/articles/articles";
import type { ArticleMarkdownLabels } from "./ArticleMarkdown.tsx";

/** What the parts of one rendered text share. */
export const ArticleTextContext = createContext<{
  images: Image[];
  labels: ArticleMarkdownLabels;
  onImageError?: () => void;
} | null>(null);

export function useArticleText() {
  const value = useContext(ArticleTextContext);
  if (value === null) throw new Error("ArticleTextContext is missing");
  return value;
}

/** An image of the text. A text names only images of its author; any other
 * source shows as its alt text (ART-IMG-001). */
export function ArticleImage({
  imageID,
  alt,
}: {
  imageID?: string;
  alt: string;
}) {
  const { images, labels, onImageError } = useArticleText();
  if (!imageID) return <span>{alt}</span>;
  const image = images.find((candidate) => candidate.image_id === imageID);
  if (!image) {
    return (
      <Typography.Text type="secondary" italic>
        {labels.imageDeleted}
      </Typography.Text>
    );
  }
  return (
    <img
      alt={alt}
      decoding="async"
      height={image.height}
      loading="lazy"
      onError={onImageError}
      src={image.url}
      width={image.width}
    />
  );
}
