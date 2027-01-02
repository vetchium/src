import assert from "node:assert/strict";
import test from "node:test";
import { createElement, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import Markdown from "react-markdown";
import rehypeHighlight from "rehype-highlight";
import rehypeKatex from "rehype-katex";
import {
  articleImageID,
  markdownFeatures,
  mermaidMayRender,
  safeArticleLinkURL,
  shiftedHeading,
  svgSize,
} from "./markdown.ts";
import { articleMarkdownOptions } from "./options.ts";

const imageID = "01890a5d-ac96-774b-bcce-b302099a8057";

// Stand-ins for the components that need a browser.
const parts = {
  image: ({ imageID: id, alt }: { imageID?: string; alt: string }) =>
    createElement("span", { "data-image": id ?? "none" }, alt),
  code: ({ text, children }: { text: string; children: ReactNode }) =>
    createElement("pre", { "data-copy": text }, children),
  diagram: ({ source }: { source: string }) =>
    createElement("figure", null, source),
};

const labels = {
  footnotes: "Footnotes",
  footnoteBack: (reference: number) => `Back ${reference}`,
  taskDone: "Done",
  taskOpen: "Not done",
};

function render(source: string, idPrefix = "a1"): string {
  return renderToStaticMarkup(
    createElement(
      Markdown,
      articleMarkdownOptions({
        idPrefix,
        parts,
        labels,
        katex: rehypeKatex as never,
        highlight: rehypeHighlight as never,
      }),
      source,
    ),
  );
}

// Every way the HTML could make the browser run or fetch something.
function assertInert(html: string, source: string): void {
  assert.doesNotMatch(
    html,
    /<(?:script|iframe|img|object|embed|form|style|link|meta|video|audio|source|svg[^>]*on)/i,
    source,
  );
  assert.doesNotMatch(html, /<[^>]*\son[a-z]+=/i, source);
  assert.doesNotMatch(
    html,
    /(?:href|src|xlink:href|action)="\s*(?:javascript|data|vbscript|file|article-image):/i,
    source,
  );
}

test("raw HTML renders as nothing", () => {
  for (const source of [
    "<script>alert(1)</script>",
    '<img src="https://evil.example/x.png" onerror="alert(1)">',
    'before <a href="javascript:alert(1)">x</a> after',
    '<iframe src="https://evil.example"></iframe>',
    "<style>@import url(https://evil.example/x.css)</style>",
    "<!-- <script>x</script> -->",
    "<div>\n\n**bold**\n\n</div>",
  ]) {
    const html = render(source);
    assertInert(html, source);
    assert.doesNotMatch(html, /evil\.example/, source);
  }
});

test("inactive links show their address and footnotes still work", () => {
  const html = renderToStaticMarkup(
    createElement(
      Markdown,
      articleMarkdownOptions({
        idPrefix: "a1",
        parts,
        labels,
        linksInactive: true,
      }),
      "[my site](https://example.com/offer) and a note.[^1]\n\n[^1]: Note.",
    ),
  );
  assert.ok(!html.includes('href="https://'), html);
  assert.ok(html.includes('title="https://example.com/offer"'), html);
  assert.ok(html.includes('href="#'), html);
});

test("only a website URL becomes a link", () => {
  for (const url of [
    "javascript:alert(1)",
    "JavaScript:alert(1)",
    "&#106;avascript:alert(1)",
    "&#x6A;avascript&colon;alert(1)",
    "javascript%3Aalert(1)",
    "java\tscript:alert(1)",
    "vbscript:x",
    "data:text/html;base64,PHNjcmlwdD4=",
    "DATA:text/html,x",
    "file:///etc/passwd",
    "http://example.com/",
    "//evil.example/x",
    "/u/somebody",
    "https://127.0.0.1/x",
    "https://user@example.com/",
    "mailto:a@example.com",
    `article-image:${imageID}`,
    "#user-content-fn-1",
    "#a1-fn-1",
  ]) {
    for (const source of [
      `[text](${url})`,
      `[text](<${url}>)`,
      `[text][r]\n\n[r]: <${url}>`,
      `<${url}>`,
    ]) {
      const html = render(source);
      assertInert(html, source);
      // A "#" link of the text's own prefix is only a footnote's.
      assert.doesNotMatch(html, /<a /, source);
    }
  }
  assert.match(
    render("[site](https://Example.com/Path/)"),
    /<a href="https:\/\/example.com\/Path" rel="noopener noreferrer nofollow ugc" referrerPolicy="no-referrer">site<\/a>/i,
  );
  assert.equal(safeArticleLinkURL("javascript:alert(1)"), undefined);
});

test("an image is only the author's, and any other source shows its alt", () => {
  for (const url of [
    "https://evil.example/pixel.png",
    "http://evil.example/pixel.png",
    "//evil.example/pixel.png",
    "data:image/png;base64,iVBORw0KGgo=",
    "data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+",
    "javascript:alert(1)",
    "/favicon.ico",
    "article-image:../../etc",
    `article-image:${imageID.toUpperCase()}`,
    `article%2Dimage:${imageID}`,
    `article-image:${imageID}?x=https://evil.example`,
  ]) {
    for (const source of [`![alt](<${url}>)`, `![alt][r]\n\n[r]: <${url}>`]) {
      const html = render(source);
      assertInert(html, source);
      assert.doesNotMatch(html, /evil\.example|favicon/, source);
      assert.match(html, /data-image="none">alt</, source);
    }
  }
  assert.match(
    render(`![a cat](article-image:${imageID})`),
    new RegExp(`data-image="${imageID}">a cat<`),
  );
  assert.equal(articleImageID(`article-image:${imageID}`), imageID);
  assert.equal(articleImageID(`article-image:${imageID} `), undefined);
});

test("math is not trusted, and a broken formula shows its source", () => {
  for (const source of [
    "$\\href{javascript:alert(1)}{x}$",
    "$\\url{javascript:alert(1)}$",
    "$\\includegraphics{https://evil.example/x.png}$",
    "$\\htmlStyle{background:url(https://evil.example)}{x}$",
    "$\\htmlData{onclick=alert(1)}{x}$",
    "$$\n\\def\\a{\\a\\a}\\a\n$$",
  ]) {
    const html = render(source);
    assert.doesNotMatch(
      html,
      /<(?:img|script|iframe)|<a [^>]*href=|style="[^"]*url\(| onclick=/i,
      source,
    );
  }
  assert.match(render("$a^2$"), /class="katex"/);
  assert.match(render("$$\na^2\n$$"), /class="katex-display"/);
  const broken = render("$\\frac{1$ after");
  assert.match(broken, /katex-error/);
  assert.match(broken, /\\frac\{1/);
  assert.match(broken, /after/);
});

test("headings render one level lower, at most level 6", () => {
  const html = render("# a\n\n## b\n\n##### e\n\n###### f\n\nSetext\n===");
  assert.doesNotMatch(html, /<h1/);
  assert.match(html, /<h2>a<\/h2>/);
  assert.match(html, /<h3>b<\/h3>/);
  assert.match(html, /<h6>e<\/h6>/);
  assert.match(html, /<h6>f<\/h6>/);
  assert.match(html, /<h2>Setext<\/h2>/);
  assert.equal(shiftedHeading(6), 6);
});

test("the footnotes of two texts on one page do not collide", () => {
  const source = "Claim[^1].\n\n[^1]: Proof.";
  const first = render(source, "first");
  const second = render(source, "second");
  const ids = (html: string) =>
    Array.from(html.matchAll(/ id="([^"]+)"/g), (match) => String(match[1]));
  assert.deepEqual(ids(first).sort(), [
    "first-fn-1",
    "first-fnref-1",
    "first-footnote-label",
  ]);
  assert.equal(
    ids(first).filter((id) => ids(second).includes(id)).length,
    0,
    second,
  );
  assert.match(first, /href="#first-fn-1"/);
  assert.match(first, /href="#first-fnref-1"/);
  assert.match(first, /aria-describedby="first-footnote-label"/);
  assert.match(first, /aria-label="Back 1"/);
});

test("tables, task lists, and code render", () => {
  const html = render(
    "| a | b |\n| :- | -: |\n| 1 | 2 |\n\n- [x] done\n- [ ] open\n\n```js\nconst a = 1;\n```",
  );
  assert.match(html, /<div class="article-scroll"><table>/);
  assert.match(html, /checked="" aria-label="Done"|aria-label="Done"/);
  assert.match(html, /aria-label="Not done"/);
  assert.match(html, /data-copy="const a = 1;"/);
  assert.match(html, /hljs-keyword/);
  assert.match(render("```mermaid\ngraph TD; A-->B\n```"), /<figure>graph TD/);
  // An unknown language stays plain code.
  assert.match(render("```nolanguage\nx\n```"), /data-copy="x"/);
});

test("only the libraries a text needs load", () => {
  assert.deepEqual(markdownFeatures("plain text"), {
    math: false,
    code: false,
  });
  assert.equal(markdownFeatures("$x$").math, true);
  assert.equal(markdownFeatures("$$\nx").math, true);
  assert.equal(markdownFeatures("```math\nx\n```").math, true);
  assert.equal(markdownFeatures("```math\nx\n```").code, false);
  assert.equal(markdownFeatures("```mermaid\nx\n```").code, false);
  assert.equal(markdownFeatures("> ```go\nx\n```").code, true);
  assert.equal(markdownFeatures("```\nx\n```").code, false);
});

test("a hostile text cannot freeze or flood a reader's page", () => {
  // At the length limit, a quadratic pattern takes minutes here.
  for (const run of ["`", "~", "$", "```", "``` ", "> "]) {
    const started = performance.now();
    markdownFeatures(run.repeat(200_000 / run.length));
    assert.ok(performance.now() - started < 1_000, run);
  }

  // ArticleMarkdown shows the source of a text that throws.
  assert.throws(() => render(">".repeat(1_000)));
  assert.match(render(`${">".repeat(50)} deep`), /deep/);

  const wide = (columns: number, rows: number) =>
    `${"|a".repeat(columns)}|\n${"|-".repeat(columns)}|\n${"|b|\n".repeat(rows)}`;
  assert.ok(render(wide(500, 4_000)).length < 200_000);
  // A table of a usual size still has its empty cells.
  assert.match(render(wide(3, 1)), /<td>b<\/td><td><\/td><td><\/td>/);
});

test("a diagram that names an external resource is not drawn", () => {
  for (const source of [
    'graph TD; A["<img src=https://evil.example/x>"]',
    "graph TD\n A@{ img: 'https://evil.example/x.png' }",
    "graph TD\n A\n style A fill:url(https://evil.example/x)",
    "graph TD\n A\n classDef c fill:u\\72l(https://evil.example)",
    '%%{init: {"themeCSS": "@import \\"https://evil.example\\";"}}%%\ngraph TD;A',
    "graph TD; A[&#60;img src=x&#62;]",
    'graph TD; A["<image href=x>"]',
  ]) {
    assert.equal(mermaidMayRender(source), false, source);
  }
  assert.equal(
    mermaidMayRender(
      "sequenceDiagram\n A->>B: GET https://example.com/a<br/>ok",
    ),
    true,
  );
  assert.deepEqual(svgSize('<svg width="100%" viewBox="0 0 10.5 20">'), {
    width: 11,
    height: 20,
  });
  assert.equal(svgSize("<svg>"), undefined);
});
