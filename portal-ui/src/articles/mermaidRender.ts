// Imported only when a text holds a diagram, so Mermaid is a chunk of its own
// (ART-MD-004).
import mermaid, { type MermaidConfig } from "mermaid";

let queue: Promise<unknown> = Promise.resolve();
let count = 0;

/** Draws one diagram and returns its SVG, or throws when it does not parse. */
export function renderDiagram(
  source: string,
  config: Pick<MermaidConfig, "themeVariables" | "darkMode">,
): Promise<string> {
  // Mermaid keeps one configuration, so two diagrams never draw at once.
  const result = queue.then(async () => {
    mermaid.initialize({
      ...config,
      theme: "base",
      startOnLoad: false,
      securityLevel: "strict",
      htmlLabels: false,
      suppressErrorRendering: true,
      // A diagram's own directives cannot change these.
      secure: [
        "secure",
        "securityLevel",
        "startOnLoad",
        "maxTextSize",
        "maxEdges",
        "suppressErrorRendering",
        "htmlLabels",
        "flowchart",
        "themeCSS",
        "themeVariables",
        "theme",
        "fontFamily",
        "altFontFamily",
        "dompurifyConfig",
      ],
    });
    count += 1;
    const { svg } = await mermaid.render(`article-diagram-${count}`, source);
    return svg;
  });
  queue = result.catch(() => undefined);
  return result;
}
