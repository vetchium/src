import {
  BoldOutlined,
  CodeOutlined,
  FunctionOutlined,
  ItalicOutlined,
  LinkOutlined,
  PictureOutlined,
  TableOutlined,
  UnorderedListOutlined,
} from "@ant-design/icons";
import { Button, Flex, Tooltip } from "antd";
import { type ReactNode, useRef } from "react";
import { useTranslation } from "react-i18next";
import type { MarkdownAction } from "./markdownEdit";

const actions: { action: MarkdownAction; icon: ReactNode }[] = [
  { action: "heading", icon: <span aria-hidden>H</span> },
  { action: "bold", icon: <BoldOutlined /> },
  { action: "italic", icon: <ItalicOutlined /> },
  { action: "link", icon: <LinkOutlined /> },
  { action: "list", icon: <UnorderedListOutlined /> },
  { action: "quote", icon: <span aria-hidden>❝</span> },
  { action: "code", icon: <CodeOutlined /> },
  { action: "table", icon: <TableOutlined /> },
  { action: "formula", icon: <FunctionOutlined /> },
];

export function MarkdownToolbar({
  onAction,
  onImages,
}: {
  onAction: (action: MarkdownAction) => void;
  onImages: (files: File[]) => void;
}) {
  const { t } = useTranslation();
  const file = useRef<HTMLInputElement>(null);
  const button = (label: string, icon: ReactNode, onClick: () => void) => (
    <Tooltip key={label} title={label}>
      <Button
        aria-label={label}
        icon={icon}
        // A press must not take the focus, and so the selection, off the text.
        onMouseDown={(event) => event.preventDefault()}
        onClick={onClick}
      />
    </Tooltip>
  );
  return (
    <Flex wrap gap={4} role="toolbar" aria-label={t("articles.editor.toolbar")}>
      {actions.map(({ action, icon }) =>
        button(t(`articles.editor.action.${action}`), icon, () =>
          onAction(action),
        ),
      )}
      {button(t("articles.editor.action.image"), <PictureOutlined />, () =>
        file.current?.click(),
      )}
      <input
        ref={file}
        type="file"
        accept="image/jpeg,image/png"
        multiple
        hidden
        onChange={(event) => {
          onImages([...(event.target.files ?? [])]);
          // The same file can be chosen again.
          event.target.value = "";
        }}
      />
    </Flex>
  );
}
