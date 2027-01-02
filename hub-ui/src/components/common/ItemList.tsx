import { Flex, theme } from "antd";
import {
  Children,
  type CSSProperties,
  isValidElement,
  type ReactNode,
  useEffect,
  useRef,
} from "react";
import { itemToFocus } from "./itemKeys";

const typingTargets =
  "input, textarea, select, [contenteditable]:not([contenteditable='false'])";

/**
 * Whether a menu, dialog, or drawer is open. Ant Design renders them outside the
 * application root, and a menu opened by a click leaves the focus on its button.
 */
function popupIsOpen(): boolean {
  const root = document.getElementById("root");
  return [...document.querySelectorAll("[role=menu], [role=dialog]")].some(
    (popup) => root?.contains(popup) !== true && popup.checkVisibility(),
  );
}

/**
 * The main list of a page. The j and k keys move the focus to the next and the
 * previous item, as in vi. The keys work from anywhere on the page, so a page
 * holds one such list.
 */
export function ItemList({
  gap,
  children,
}: {
  gap: "middle" | "large";
  children: ReactNode;
}) {
  const { token } = theme.useToken();
  const list = useRef<HTMLElement>(null);
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "j" && event.key !== "k") return;
      if (
        event.defaultPrevented ||
        event.isComposing ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey
      )
        return;
      if (list.current === null || !(event.target instanceof Element)) return;
      if (event.target.closest(typingTargets) !== null || popupIsOpen()) return;
      const items = [...list.current.children] as HTMLElement[];
      const next = itemToFocus(
        items.map((item) => item.getBoundingClientRect()),
        items.findIndex((item) => item.contains(document.activeElement)),
        event.key === "j" ? 1 : -1,
        window.innerHeight,
      );
      const item = next === undefined ? undefined : items[next];
      if (item === undefined) return;
      event.preventDefault();
      item.focus({ preventScroll: true });
      // An item taller than the window shows its start in both directions.
      item.scrollIntoView({
        block: item.offsetHeight > window.innerHeight ? "start" : "nearest",
      });
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);
  return (
    <Flex
      vertical
      gap={gap}
      ref={list}
      className="item-list"
      style={
        {
          "--item-focus": token.colorPrimary,
          "--item-radius": `${token.borderRadiusLG}px`,
        } as CSSProperties
      }
    >
      {Children.map(children, (child) =>
        isValidElement(child) ? (
          <article key={child.key} tabIndex={-1}>
            {child}
          </article>
        ) : null,
      )}
    </Flex>
  );
}
