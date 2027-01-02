// Pure rules for rendering the Markdown of another user (ART-MD-*). No React,
// so the Node tests can read them.
import { isWebsiteURL, normalizeWebsiteURL } from "typespec/hub/profile/public";

/** The only image source a text may name (ART-IMG-001). */
const imageSource =
  /^article-image:([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$/;

export function articleImageID(source: string): string | undefined {
  return imageSource.exec(source)?.[1];
}

/** The URL of a link that may render (PROF-WEB-002), else undefined. */
export function safeArticleLinkURL(value: string): string | undefined {
  const normalized = normalizeWebsiteURL(value);
  return isWebsiteURL(normalized) ? normalized : undefined;
}

/** The prefix of every footnote ID of one rendered text (ART-MD-003). */
export function footnotePrefix(idPrefix: string): string {
  return `${idPrefix.replace(/[^A-Za-z0-9_-]/g, "-")}-`;
}

export interface MarkdownFeatures {
  math: boolean;
  code: boolean;
}

/** What a text needs loaded (ART-MD-004). It errs toward loading: a dollar sign
 * in prose loads KaTeX and changes nothing. A fence matches only at the start of
 * its run: from every character, a long run would take quadratic time. */
export function markdownFeatures(source: string): MarkdownFeatures {
  return {
    math: /\$[^$]*\$|^[ \t>]*\$\$|(?<![`~])(?:`{3,}|~{3,})[ \t]*math\b/m.test(
      source,
    ),
    code: /(?<![`~])(?:`{3,}|~{3,})[ \t]*(?!(?:mermaid|math)\b)[^\s`~]/.test(
      source,
    ),
  };
}

/** The deepest nesting of Markdown nodes that renders. A list level takes two.
 * Deeper texts overflow the stack of the renderer or the browser. */
export const maxDepth = 200;

/** The most empty cells that short rows of one table are filled up with. */
export const maxFilledCells = 10_000;

/** The heading level a heading of the text renders at. The title is the level 1
 * heading (ART-MD-003). */
export function shiftedHeading(depth: number): number {
  return Math.min(depth + 1, 6);
}

// Mermaid draws in a temporary element of the page before the SVG becomes an
// image. In that moment a style or an HTML label can request a URL, so a
// diagram that names one is not drawn. The Content Security Policy also blocks
// the request in the built portal.
const mermaidExternal =
  /url\s*\(|@import|image-set\s*\(|<\s*\/?\s*(?:img|image|iframe|link|style|script|object|embed|video|audio|source|use|svg)\b|\bimg\s*["']?\s*:|\\[0-9a-f]{1,6}|&#/i;

export function mermaidMayRender(source: string): boolean {
  return !mermaidExternal.test(source);
}

/** The drawn size of a Mermaid SVG, which states only a percentage width. */
export function svgSize(
  svg: string,
): { width: number; height: number } | undefined {
  const box = /<svg[^>]*\sviewBox="([^"]+)"/.exec(svg)?.[1];
  const [, , width, height] = box?.split(/[\s,]+/).map(Number) ?? [];
  if (!width || !height || width <= 0 || height <= 0) return undefined;
  return { width: Math.ceil(width), height: Math.ceil(height) };
}
