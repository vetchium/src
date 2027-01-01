/** The Markdown toolbar of the editor (ART-UI-002). */

export type MarkdownAction =
  | "heading"
  | "bold"
  | "italic"
  | "link"
  | "list"
  | "quote"
  | "code"
  | "table"
  | "formula";

/** Replaces `from` to `to` with `text`, then selects `selectStart` to
 * `selectEnd` of the new value. */
export interface TextEdit {
  from: number;
  to: number;
  text: string;
  selectStart: number;
  selectEnd: number;
}

function wrap(
  value: string,
  start: number,
  end: number,
  before: string,
  after: string,
): TextEdit {
  return {
    from: start,
    to: end,
    text: `${before}${value.slice(start, end)}${after}`,
    selectStart: start + before.length,
    selectEnd: end + before.length,
  };
}

/** Puts the mark before each line that the selection touches. */
function prefixLines(
  value: string,
  start: number,
  end: number,
  mark: string,
): TextEdit {
  const from = value.lastIndexOf("\n", start - 1) + 1;
  // A selection that ends after a line break does not touch the next line.
  const last = end > start && value[end - 1] === "\n" ? end - 1 : end;
  const found = value.indexOf("\n", last);
  const to = found === -1 ? value.length : found;
  const text = value
    .slice(from, to)
    .split("\n")
    .map((line) => `${mark}${line}`)
    .join("\n");
  const caret = start === end;
  return {
    from,
    to,
    text,
    selectStart: caret ? start + mark.length : from,
    selectEnd: caret ? start + mark.length : from + text.length,
  };
}

/** A block of its own, with an empty line around it. */
function block(
  value: string,
  start: number,
  end: number,
  before: string,
  inner: string,
  after: string,
): TextEdit {
  const lead = value.slice(0, start);
  const rest = value.slice(end);
  const open =
    lead === "" || lead.endsWith("\n\n")
      ? ""
      : lead.endsWith("\n")
        ? "\n"
        : "\n\n";
  const close =
    rest.startsWith("\n\n") || rest === ""
      ? ""
      : rest.startsWith("\n")
        ? "\n"
        : "\n\n";
  const selectStart = start + open.length + before.length;
  return {
    from: start,
    to: end,
    text: `${open}${before}${inner}${after}${close}`,
    selectStart,
    selectEnd: selectStart + inner.length,
  };
}

const table = "|  |  |\n| --- | --- |\n|  |  |";

export function markdownEdit(
  action: MarkdownAction,
  value: string,
  start: number,
  end: number,
): TextEdit {
  const selected = value.slice(start, end);
  switch (action) {
    case "heading":
      return prefixLines(value, start, end, "## ");
    case "list":
      return prefixLines(value, start, end, "- ");
    case "quote":
      return prefixLines(value, start, end, "> ");
    case "bold":
      return wrap(value, start, end, "**", "**");
    case "italic":
      return wrap(value, start, end, "*", "*");
    case "link": {
      const edit = wrap(value, start, end, "[", "]()");
      // With a text chosen, the address is what is left to type.
      if (selected === "") return edit;
      const inAddress = start + edit.text.length - 1;
      return { ...edit, selectStart: inAddress, selectEnd: inAddress };
    }
    case "code": {
      const line = start === 0 || value[start - 1] === "\n";
      return selected.includes("\n") || (selected === "" && line)
        ? block(value, start, end, "```\n", selected, "\n```")
        : wrap(value, start, end, "`", "`");
    }
    case "formula":
      return block(value, start, end, "$$\n", selected, "\n$$");
    case "table": {
      const edit = block(value, end, end, "", table, "");
      const firstCell = edit.selectStart + 2;
      return { ...edit, selectStart: firstCell, selectEnd: firstCell };
    }
  }
}
