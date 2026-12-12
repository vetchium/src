import { RetweetOutlined } from "@ant-design/icons";
import { App, Button, Dropdown, Modal, Tooltip } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Post } from "typespec/hub/posts/posts";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { PostEmbed } from "./PostEmbed";
import { QuoteDialog } from "./QuoteComposer";
import { useRepeatMutation, useUndoRepeatMutation } from "./queries";

/**
 * The re-share icon and its menu (PST-UI-019). The icon is filled green while
 * the viewer has a Repeat of the post. Repeat or Undo repeat saves at
 * once and says what happened; Quote opens the quote dialog. Every tier may
 * repeat, so only a block by the owner disables the icon. A viewer who
 * repeated the post can always undo it: the icon stays enabled and the menu
 * offers only Undo repeat. Quote stays disabled on the viewer's own post,
 * Repeat does not (PST-RPT-002).
 */
export function ReshareMenu({
  post,
  quoteReason,
  blockedReason,
  onRepeatCounted,
}: {
  post: Post;
  /** Why quoting is not possible (PST-UI-010). */
  quoteReason?: string;
  /** Why the whole icon is disabled (PST-UI-012). */
  blockedReason?: string;
  /** Called once a Repeat (1) or an Undo repeat (-1) is saved. */
  onRepeatCounted: (change: 1 | -1) => void;
}) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const repeat = useRepeatMutation();
  const undo = useUndoRepeatMutation();
  const [quoting, setQuoting] = useState(false);
  const error = repeat.error ?? undo.error;
  const pending = repeat.isPending || undo.isPending;
  const undoing = post.viewer_repeated;
  const disabledReason = undoing ? undefined : blockedReason;
  const menuLabel = t(
    undoing ? "posts.repeat.menuRepeated" : "posts.repeat.menu",
  );
  return (
    <>
      <Dropdown
        trigger={["click"]}
        disabled={disabledReason !== undefined}
        menu={{
          items: [
            {
              key: "repeat",
              label: t(undoing ? "posts.repeat.undo" : "posts.repeat.button"),
              disabled: pending,
            },
            ...(blockedReason !== undefined
              ? []
              : [
                  {
                    key: "quote",
                    label: t("posts.quote.button"),
                    disabled: quoteReason !== undefined,
                    title: quoteReason,
                  },
                ]),
          ],
          onClick: ({ key }) => {
            if (key === "quote") {
              setQuoting(true);
              return;
            }
            if (undoing) {
              undo.mutate(post.post_id, {
                onSuccess: () => {
                  onRepeatCounted(-1);
                  void message.success(t("posts.repeat.undone"));
                },
              });
              return;
            }
            repeat.mutate(
              { owner: post.owner.handle, post_id: post.post_id },
              {
                onSuccess: () => {
                  onRepeatCounted(1);
                  void message.success(t("posts.repeat.done"));
                },
              },
            );
          },
        }}
      >
        <Tooltip title={disabledReason ?? menuLabel}>
          <span>
            <Button
              color={undoing ? "green" : "default"}
              variant={undoing ? "filled" : "text"}
              size="small"
              icon={<RetweetOutlined />}
              aria-label={menuLabel}
              aria-haspopup="menu"
              disabled={disabledReason !== undefined}
            />
          </span>
        </Tooltip>
      </Dropdown>
      <QuoteDialog
        title={t("posts.quote.title")}
        open={quoting}
        onClose={() => setQuoting(false)}
        target={{
          type: "timeline_post",
          owner: post.owner.handle,
          post_id: post.post_id,
        }}
        preview={<PostEmbed embed={{ state: "post", post }} preview />}
      />
      <Modal
        open={error !== null}
        footer={null}
        onCancel={() => {
          repeat.reset();
          undo.reset();
        }}
      >
        <APIErrorAlert error={error} />
      </Modal>
    </>
  );
}
