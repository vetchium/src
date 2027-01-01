import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import {
  expectImage,
  HubArticlesAPI,
  publishArticle,
} from "../lib/hub-articles.ts";
import { Cast } from "../lib/hub-posts.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import { makePNG } from "../lib/profile-picture-fixture.ts";

declare global {
  interface Window {
    injected?: string[];
    violations?: string[];
  }
}

const external = "https://evil.example";

const text = (imageID: string) =>
  [
    "# Top heading",
    "",
    `![A picture](article-image:${imageID})`,
    "",
    "![Gone](article-image:01890a5d-ac96-774b-bcce-b302099a8057)",
    "",
    `![External picture](${external}/p.png)`,
    "",
    `![Data picture](data:image/gif;base64,R0lGODlhAQABAAAAACw=)`,
    "",
    "[Safe link](https://example.com/x)",
    "[Script link](javascript:window.injected.push('link'))",
    "[Encoded link](java&#115;cript:window.injected.push('encoded'))",
    "[Percent link](javascript%3Awindow.injected.push('percent'))",
    "[Data link](data:text/html;base64,PHNjcmlwdD48L3NjcmlwdD4=)",
    "<javascript:window.injected.push('autolink')>",
    "",
    "<script>window.injected.push('script')</script>",
    `<img src="${external}/raw.png" onerror="window.injected.push('img')">`,
    `<iframe src="${external}/frame"></iframe>`,
    "",
    "Inline math $E = mc^2$ and a footnote[^1].",
    "",
    "$$",
    "\\sum_{i=1}^{n} i = \\frac{n(n+1)}{2} + \\int_0^\\infty e^{-x^2}\\,dx = \\text{a rather long formula that must scroll sideways on a phone}",
    "$$",
    "",
    "Broken $\\frac{1$ formula.",
    "",
    `Hostile $\\href{javascript:window.injected.push('katex')}{press} \\includegraphics{${external}/k.png}$ formula.`,
    "",
    "```go",
    "func main() {",
    '\tfmt.Println("a long line of code that must scroll sideways inside its own block on a phone screen")',
    "}",
    "```",
    "",
    "```mermaid",
    "flowchart LR",
    "  A[Write] --> B{Publish?}",
    "  B -->|yes| C[Readers]",
    "```",
    "",
    "```mermaid",
    "not a diagram",
    "```",
    "",
    "```mermaid",
    "flowchart TD",
    `  A["<img src=${external}/node.png>"]`,
    "```",
    "",
    "```mermaid",
    `%%{init: {"themeCSS": "* { background: \\75rl(${external}/css) }", "htmlLabels": true, "securityLevel": "loose"}}%%`,
    "flowchart TD",
    "  Themed",
    "```",
    "",
    "```mermaid",
    "flowchart TD",
    "  Clicked",
    `  click Clicked href "javascript:window.injected.push('mermaid')"`,
    "```",
    "",
    "| Region | Latency | Notes about the region and its behaviour |",
    "| --- | ---: | --- |",
    "| sgp | 10 | A long note that pushes the table wider than a phone |",
    "",
    "- [x] Finished item",
    "- [ ] Waiting item",
    "",
    "> A quotation.",
    "",
    "[^1]: The proof.",
  ].join("\n");

test("an Article with every construct renders safely and fits a phone (ART-MD-002, ART-MD-005 to ART-MD-007)", async ({
  page,
  context,
  request,
}) => {
  test.setTimeout(120_000);
  const cast = new Cast(request);
  try {
    const author = await cast.silver("sgp", "Markdown Author");
    const api = new HubArticlesAPI(new HubAPI(request, "sgp"));
    const image = await expectImage(
      await api.upload("image/png", makePNG(900, 300), {
        token: author.token,
        idempotencyKey: hubIdempotencyKey(),
      }),
    );
    const article = await publishArticle(api, author, {
      title: "Every construct",
      body: text(image.image_id),
    });

    const hosts = new Set<string>();
    context.on("request", (sent) => {
      const url = new URL(sent.url());
      if (url.protocol.startsWith("http")) hosts.add(url.hostname);
    });
    const messages: string[] = [];
    page.on("console", (message) => messages.push(message.text()));
    const dialogs: string[] = [];
    page.on("dialog", (dialog) => {
      dialogs.push(dialog.message());
      void dialog.dismiss();
    });
    await page.addInitScript(() => {
      window.injected = [];
      window.violations = [];
      document.addEventListener("securitypolicyviolation", (event) =>
        window.violations?.push(
          `${event.violatedDirective} ${event.blockedURI}`,
        ),
      );
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`${HUB_PORTAL}/login`);
    await page.getByLabel("Email address").fill(author.email);
    await page.getByLabel("Password", { exact: true }).fill(author.password);
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page).toHaveURL(`${HUB_PORTAL}/`);
    await page.goto(
      `${HUB_PORTAL}/u/${author.handle}/articles/${article.slug}`,
    );
    const body = page.locator(".article-markdown");

    // A heading sits below the title.
    await expect(
      body.getByRole("heading", { level: 2, name: "Top heading" }),
    ).toBeVisible();
    await expect(body.getByRole("img", { name: "A picture" })).toBeVisible();
    await expect(body.getByText("Image deleted")).toBeVisible();
    await expect(body.getByText("External picture")).toBeVisible();
    await expect(body.getByText("Data picture")).toBeVisible();

    const safe = body.getByRole("link", { name: "Safe link" });
    await expect(safe).toHaveAttribute("href", "https://example.com/x");
    await expect(safe).toHaveAttribute(
      "rel",
      "noopener noreferrer nofollow ugc",
    );
    for (const name of [
      "Script link",
      "Encoded link",
      "Percent link",
      "Data link",
    ]) {
      await expect(body.getByText(name)).toBeVisible();
      await expect(body.getByRole("link", { name })).toHaveCount(0);
    }
    await expect(
      body.locator(
        'a[href^="javascript" i], a[href^="data" i], script, iframe, img[onerror]',
      ),
    ).toHaveCount(0);

    await expect(body.locator(".katex").first()).toBeVisible();
    // A formula and a diagram that do not parse show their source.
    await expect(body.getByText("\\frac{1", { exact: false })).toBeVisible();
    await expect(body.getByText("not a diagram")).toBeVisible();
    await expect(body.getByText(`${external}/node.png`)).toBeVisible();
    await expect(body.getByText("themeCSS", { exact: false })).toBeVisible();
    await expect(
      body.getByRole("img", { name: "Diagram" }).first(),
    ).toHaveAttribute("src", /^data:image\/svg\+xml/);
    await expect(body.getByRole("img", { name: "Diagram" })).toHaveCount(2);
    for (const diagram of await body
      .getByRole("img", { name: "Diagram" })
      .all()) {
      await expect
        .poll(() =>
          diagram.evaluate((img) => (img as HTMLImageElement).naturalWidth),
        )
        .toBeGreaterThan(0);
    }
    await expect
      .poll(() =>
        page.evaluate(async () => {
          await document.fonts.ready;
          return [...document.fonts].some(
            (font) => font.family.includes("KaTeX") && font.status === "loaded",
          );
        }),
      )
      .toBe(true);

    await expect(body.getByRole("table")).toBeVisible();
    await expect(
      body.getByRole("checkbox", { name: "Done", exact: true }),
    ).toBeChecked();
    await expect(
      body.getByRole("checkbox", { name: "Not done" }),
    ).not.toBeChecked();
    await expect(body.getByRole("blockquote")).toHaveText("A quotation.");
    await expect(body.getByText("The proof.")).toBeVisible();
    await expect(
      body.getByRole("button", { name: /copy/i }).first(),
    ).toBeVisible();

    await expect(body.locator(".katex a, .katex img")).toHaveCount(0);
    expect(
      await page.evaluate(
        () =>
          document.documentElement.scrollWidth -
          document.documentElement.clientWidth,
      ),
    ).toBe(0);
    expect(
      await page.evaluate(() => ({
        injected: window.injected,
        violations: window.violations,
      })),
    ).toEqual({ injected: [], violations: [] });
    expect(dialogs).toEqual([]);
    expect(
      messages.filter((message) => /Content Security Policy/i.test(message)),
    ).toEqual([]);
    expect(
      [...hosts].filter(
        (host) => !host.endsWith(".localhost") && host !== "localhost",
      ),
    ).toEqual([]);
  } finally {
    cast.cleanup();
  }
});
