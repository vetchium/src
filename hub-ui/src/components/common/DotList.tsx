import { Flex } from "antd";
import { Children, type ReactNode } from "react";

/**
 * Items on one line, separated by a middle dot that wraps with the item it
 * precedes, so a narrow screen never leaves a dot at the end of a line.
 */
export function DotList({ children }: { children: ReactNode }) {
  const items = Children.toArray(children);
  return (
    <Flex wrap gap="0 8px" align="baseline">
      {items.map((item, index) => (
        <span
          // The children are fixed positions of one header.
          // biome-ignore lint/suspicious/noArrayIndexKey: order never changes
          key={index}
          style={{ whiteSpace: index === 0 ? undefined : "nowrap" }}
        >
          {index > 0 ? <span aria-hidden="true">· </span> : null}
          {item}
        </span>
      ))}
    </Flex>
  );
}
