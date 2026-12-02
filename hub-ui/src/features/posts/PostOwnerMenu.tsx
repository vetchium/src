import { EllipsisOutlined } from "@ant-design/icons";
import { App, Button, Dropdown, Modal } from "antd";
import { useTranslation } from "react-i18next";
import type { Post } from "typespec/hub/posts/posts";
import { planIncludes, SilverTier } from "typespec/hub/subscriptions/plans";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { useMySubscriptionQuery } from "../subscriptions/queries";
import { useRemovePostMutation, useSetPostRepliesMutation } from "./queries";
import { insideEditWindow } from "./time";

/**
 * The owner's actions on a post behind one menu button, so none shows openly
 * (PST-UI-009): Allow replies saves at once, Remove asks first, and Edit
 * appears where the caller can edit (the post page), inside its window.
 */
export function PostOwnerMenu({
  post,
  onEdit,
  onRemoved,
}: {
  post: Post;
  onEdit?: () => void;
  onRemoved?: () => void;
}) {
  const { t } = useTranslation();
  const { message, modal } = App.useApp();
  const setReplies = useSetPostRepliesMutation();
  const remove = useRemovePostMutation();
  const subscription = useMySubscriptionQuery();
  // A top-level post stays frozen while its author is below Silver; a quote
  // does not (PST-POS-008).
  const entitled =
    post.kind !== "post" ||
    (subscription.isSuccess &&
      planIncludes(subscription.data.plan_oid, SilverTier));
  const canEdit =
    onEdit !== undefined && entitled && insideEditWindow(post.created_at);
  const error = setReplies.error ?? remove.error;
  const allow = !post.allow_replies;
  return (
    <>
      <Dropdown
        trigger={["click"]}
        menu={{
          items: [
            ...(canEdit
              ? [{ key: "edit", label: t("posts.edit.button") }]
              : []),
            {
              key: "replies",
              label: t(
                allow
                  ? "posts.allowReplies.turnOn"
                  : "posts.allowReplies.turnOff",
              ),
              disabled: setReplies.isPending,
            },
            {
              key: "remove",
              label: t("posts.remove.button"),
              danger: true,
              disabled: remove.isPending,
            },
          ],
          onClick: ({ key }) => {
            if (key === "edit") onEdit?.();
            if (key === "replies") {
              setReplies.mutate(
                { post_id: post.post_id, allow_replies: allow },
                {
                  onSuccess: () =>
                    void message.success(
                      t(
                        allow
                          ? "posts.allowReplies.on"
                          : "posts.allowReplies.off",
                      ),
                    ),
                },
              );
            }
            if (key === "remove") {
              modal.confirm({
                title: t("posts.remove.title"),
                content: t("posts.remove.content"),
                okText: t("posts.remove.button"),
                cancelText: t("common.cancel"),
                okButtonProps: { danger: true },
                onOk: () =>
                  remove.mutateAsync(post).then(() => {
                    void message.success(t("posts.remove.done"));
                    onRemoved?.();
                  }),
              });
            }
          },
        }}
      >
        <Button
          type="text"
          size="small"
          icon={<EllipsisOutlined />}
          aria-label={t("posts.menu.label")}
          aria-haspopup="menu"
        />
      </Dropdown>
      <Modal
        open={error !== null}
        footer={null}
        onCancel={() => {
          setReplies.reset();
          remove.reset();
        }}
      >
        <APIErrorAlert error={error} />
      </Modal>
    </>
  );
}
