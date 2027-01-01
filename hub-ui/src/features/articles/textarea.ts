import type { TextEdit } from "./markdownEdit";

/** Makes an edit in the focused field so that Undo takes it back. */
export function typeInto(area: HTMLTextAreaElement, edit: TextEdit): void {
  area.focus();
  area.setSelectionRange(edit.from, edit.to);
  // `execCommand` is deprecated, but nothing else adds to the browser's undo
  // history.
  const typed =
    edit.text === ""
      ? document.execCommand("delete")
      : document.execCommand("insertText", false, edit.text);
  if (!typed) replaceIn(area, edit);
  area.setSelectionRange(edit.selectStart, edit.selectEnd);
}

/** Makes an edit without moving the author's focus or selection. */
export function replaceIn(area: HTMLTextAreaElement, edit: TextEdit): void {
  area.setRangeText(edit.text, edit.from, edit.to, "preserve");
  area.dispatchEvent(new Event("input", { bubbles: true }));
}
