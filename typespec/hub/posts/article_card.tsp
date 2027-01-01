import "@typespec/http";

namespace Vetchium.Hub.Posts;

/** An image that a text refers to, with a signed URL (ART-IMG-007). */
model ArticleImage {
  /** The lowercase UUID that the text names as `article-image:<image-id>`. */
  image_id: string;

  url: url;
  width: int32;
  height: int32;
}

/** What a `Post` of kind `article` carries in place of `body` (ART-RD-002). */
model ArticleCard {
  slug: string;
  title: string;

  /** The first part of the newest version, as Markdown (ART-RD-003). */
  excerpt: string;

  excerpt_truncated: boolean;

  /** The images that the excerpt names. */
  images: ArticleImage[];

  reading_minutes: int32;
  updated_at: utcDateTime;
}
