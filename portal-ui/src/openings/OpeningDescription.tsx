import Markdown from "react-markdown";
import { openingMarkdownOptions } from "./markdown.ts";

export function OpeningDescription({
  source,
  linksInactive,
}: {
  source: string;
  linksInactive?: boolean;
}) {
  return (
    <Markdown {...openingMarkdownOptions(source, linksInactive)}>
      {source}
    </Markdown>
  );
}
