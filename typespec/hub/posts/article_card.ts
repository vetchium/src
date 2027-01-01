/** An image that a text refers to, with a signed URL (ART-IMG-007). */
export interface ArticleImage {
  image_id: string;
  url: string;
  width: number;
  height: number;
}

/** What a `Post` of kind `article` carries in place of `body`
 * (ART-RD-002). */
export interface ArticleCard {
  slug: string;
  title: string;
  /** The first part of the newest version, as Markdown (ART-RD-003). */
  excerpt: string;
  excerpt_truncated: boolean;
  /** The images that the excerpt names. */
  images: ArticleImage[];
  reading_minutes: number;
  updated_at: string;
}
