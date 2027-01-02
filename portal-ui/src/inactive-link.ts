import { createElement, type ReactElement, type ReactNode } from "react";

/** A link in reviewed words: it shows its address on hover and goes nowhere
 * (MOD-UI-008). */
export function inactiveLink(url: string, children: ReactNode): ReactElement {
  return createElement(
    "span",
    { className: "inactive-link", title: url },
    children,
  );
}
