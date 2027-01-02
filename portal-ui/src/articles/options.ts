// The react-markdown options of an Article text (ART-MD-*). The components that
// need a browser come from the caller, so the Node tests render the same
// pipeline.
import { type ComponentType, createElement, type ReactNode } from "react";
import type { Components, Options } from "react-markdown";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { inactiveLink } from "../inactive-link.ts";
import {
  articleImageID,
  footnotePrefix,
  maxDepth,
  maxFilledCells,
  safeArticleLinkURL,
  shiftedHeading,
} from "./markdown.ts";

interface TreeNode {
  type: string;
  depth?: number;
  align?: unknown[] | null;
  tagName?: string;
  value?: string;
  properties?: Record<string, unknown>;
  children?: TreeNode[];
}

type Pluggable = NonNullable<Options["rehypePlugins"]>[number];

export interface ArticleMarkdownParts {
  image: ComponentType<{ imageID?: string; alt: string }>;
  code: ComponentType<{ text: string; children: ReactNode }>;
  diagram: ComponentType<{ source: string }>;
}

export interface ArticleMarkdownSettings {
  idPrefix: string;
  parts: ArticleMarkdownParts;
  labels: {
    footnotes: string;
    footnoteBack: (reference: number) => string;
    taskDone: string;
    taskOpen: string;
  };
  /** Links to other places show their address and cannot be followed. Links
   * within the text, such as footnotes, still work. */
  linksInactive?: boolean;
  /** rehype-katex, once the text needs it and it has loaded. */
  katex?: Pluggable;
  /** rehype-highlight, once the text needs it and it has loaded. */
  highlight?: Pluggable;
  errorColor?: string;
}

function checkDepth(node: TreeNode, depth: number): void {
  if (depth > maxDepth) throw new Error("Article text is nested too deep");
  for (const child of node.children ?? []) checkDepth(child, depth + 1);
}

/** Refuses a text that would overflow the stack, and keeps a wide table of
 * short rows from growing into millions of cells. */
const limitTree = () => (tree: unknown) => {
  checkDepth(tree as TreeNode, 0);
  walk(tree as TreeNode, (node) => {
    if (node.type !== "table" || !node.align) return;
    const columns = node.align.length;
    let filled = 0;
    for (const row of node.children ?? []) {
      filled += Math.max(0, columns - (row.children?.length ?? 0));
    }
    // Rows are filled up to the column count of `align`, and only then.
    if (filled > maxFilledCells) node.align = undefined;
  });
};

function walk(node: TreeNode, visit: (node: TreeNode) => void): void {
  visit(node);
  for (const child of node.children ?? []) walk(child, visit);
}

const shiftHeadings = () => (tree: unknown) => {
  walk(tree as TreeNode, (node) => {
    if (node.type === "heading" && node.depth) {
      node.depth = shiftedHeading(node.depth);
    }
  });
};

// remark-rehype prefixes every footnote ID but that of the section's heading,
// which would collide between two texts on one page.
const prefixFootnoteHeading = (prefix: string) => () => (tree: unknown) => {
  const label = "footnote-label";
  walk(tree as TreeNode, (node) => {
    const properties = node.properties;
    if (!properties) return;
    if (properties.id === label) properties.id = `${prefix}${label}`;
    const describedBy = properties.ariaDescribedBy;
    if (Array.isArray(describedBy)) {
      properties.ariaDescribedBy = describedBy.map((id) =>
        id === label ? `${prefix}${label}` : id,
      );
    }
  });
};

function text(node: TreeNode): string {
  if (node.type === "text") return node.value ?? "";
  return (node.children ?? []).map(text).join("");
}

export function articleMarkdownOptions({
  idPrefix,
  parts,
  labels,
  linksInactive,
  katex,
  highlight,
  errorColor,
}: ArticleMarkdownSettings): Options {
  const prefix = footnotePrefix(idPrefix);
  const rehypePlugins: Pluggable[] = [];
  if (katex) {
    // ART-MD-005. maxSize also keeps one formula from drawing an enormous rule.
    rehypePlugins.push([
      katex as never,
      {
        trust: false,
        throwOnError: false,
        maxExpand: 1000,
        maxSize: 50,
        strict: "ignore",
        errorColor,
      },
    ]);
  }
  if (highlight) {
    rehypePlugins.push([
      highlight as never,
      { plainText: ["mermaid", "math"] },
    ]);
  }
  rehypePlugins.push(prefixFootnoteHeading(prefix));

  const components: Components = {
    a: ({ node, href, children, ...rest }) => {
      const footnote =
        node?.properties.dataFootnoteRef !== undefined ||
        node?.properties.dataFootnoteBackref !== undefined;
      if (footnote && href?.startsWith(`#${prefix}`)) {
        return createElement("a", { ...rest, href }, children);
      }
      const url = href ? safeArticleLinkURL(href) : undefined;
      if (!url) return children;
      if (linksInactive) return inactiveLink(url, children);
      return createElement(
        "a",
        {
          href: url,
          rel: "noopener noreferrer nofollow ugc",
          referrerPolicy: "no-referrer",
        },
        children,
      );
    },
    img: ({ src, alt }) =>
      createElement(parts.image, {
        imageID: typeof src === "string" ? articleImageID(src) : undefined,
        alt: alt ?? "",
      }),
    pre: ({ node, children }) => {
      const code = (node as TreeNode | undefined)?.children?.[0];
      const classes = code?.properties?.className;
      const source = code ? text(code).replace(/\n$/, "") : "";
      if (Array.isArray(classes) && classes.includes("language-mermaid")) {
        return createElement(parts.diagram, { source });
      }
      return createElement(parts.code, { text: source, children });
    },
    table: ({ node, ...rest }) =>
      createElement(
        "div",
        { className: "article-scroll" },
        createElement("table", rest),
      ),
    input: ({ node, checked, ...rest }) =>
      createElement("input", {
        ...rest,
        checked,
        readOnly: true,
        "aria-label": checked ? labels.taskDone : labels.taskOpen,
      }),
  };

  return {
    // ART-MD-002: no rehype-raw, and raw HTML renders as nothing.
    skipHtml: true,
    remarkPlugins: [remarkGfm, remarkMath, limitTree, shiftHeadings],
    remarkRehypeOptions: {
      clobberPrefix: prefix,
      footnoteLabel: labels.footnotes,
      // The text form of the arrow, which no system draws as an emoji.
      footnoteBackContent: "\u21a9\ufe0e",
      footnoteBackLabel: (reference) => labels.footnoteBack(reference + 1),
    },
    rehypePlugins,
    urlTransform: (url, key, node) => {
      if (node.tagName === "img" && key === "src") {
        return articleImageID(url) ? url : "";
      }
      if (node.tagName === "a" && key === "href") {
        return url.startsWith(`#${prefix}`)
          ? url
          : (safeArticleLinkURL(url) ?? "");
      }
      return "";
    },
    components,
  };
}
