# T08 Hub portal: Render Article Markdown

## Requirements

ART-IMG-001, ART-IMG-005, ART-IMG-007, ART-MD-001 to ART-MD-008.

## Guides

`ui.md`, `ux.md`, `typescript.md`, `articles.md`.

## Exemplars

- `portal-ui/src/openings/markdown.ts` (`safeOpeningLinkURL`, options).
- `portal-ui/src/openings.test.ts` for tests without a browser.

## Steps

1. Add to `hub-ui/package.json` with exact versions: `remark-gfm`,
   `remark-math`, `rehype-katex`, `katex`, `rehype-highlight`, `mermaid`. Each
   must be maintained and under MIT, BSD, ISC, or Apache-2.0; write the license
   of each in the commit message. Update every offline build list that
   `builds.md` names.
2. `hub-ui/src/features/articles/ArticleMarkdown.tsx` with props `source`,
   `images`, `idPrefix`, and `onImageError`. Helpers in `markdown.ts` with no
   React: the URL rule, the detection of math, code, and Mermaid, and the
   heading shift.
3. `MermaidDiagram.tsx`, `CodeBlock.tsx`, and `ArticleImage.tsx` (width and
   height set so the page does not jump, `loading="lazy"`, `decoding="async"`,
   "Image deleted" when the ID is not in `images`).
4. Strings in `de.ts`, `en.ts`, and `ta.ts`.
5. Check the built chunks: the main bundle does not grow by more than 2 kB, and
   KaTeX, the highlighter, and Mermaid are separate.

## Tests

Node tests of `markdown.ts` and server-rendered output: raw HTML, a
`javascript:` link, a `data:` image, an external image, an `article-image:` ID
that is missing, footnotes with two prefixes, tables, task lists, a broken
formula, and nested headings.

## Checks

`make hub-ui-check`, `make fmt`.

## Acceptance

- The Content Security Policy in `portal-ui/src/security-headers.ts` is
  unchanged.

## Carried over

From M2: a card's `images` holds only the author's images that the excerpt
names. An excerpt can end inside a list or a quote, but never inside an open
code fence or `$$` block.
