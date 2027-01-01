import { EllipsisOutlined } from "@ant-design/icons";
import { App, Button, Dropdown, Modal } from "antd";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import type { Post } from "typespec/hub/posts/posts";
import { planIncludes, SilverTier } from "typespec/hub/subscriptions/plans";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { articleEditPath } from "../articles/paths";
import { useUnpublishArticleMutation } from "../articles/queries";
import { useMySubscriptionQuery } from "../subscriptions/queries";
import { useRemovePostMutation, useSetPostRepliesMutation } from "./queries";
import { insideEditWindow } from "./time";

/**
 * The owner's actions on a post behind one menu button, so none shows openly
 * (PST-UI-009): Allow replies saves at once, Remove asks first, and Edit
 * appears where the caller can edit (the post page), inside its window. An
 * Article has Edit, which opens its editor, and Unpublish in place of Remove.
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
  const navigate = useNavigate();
  const setReplies = useSetPostRepliesMutation();
  const remove = useRemovePostMutation();
  const unpublish = useUnpublishArticleMutation();
  const subscription = useMySubscriptionQuery();
  const article = post.kind === "article";
  // A top-level post stays frozen while its author is below Silver; a quote
  // does not (PST-POS-008). The editor of an Article opens on every plan.
  const entitled =
    post.kind !== "post" ||
    (subscription.isSuccess &&
      planIncludes(subscription.data.plan_oid, SilverTier));
  const canEdit =
    article ||
    (onEdit !== undefined && entitled && insideEditWindow(post.created_at));
  const error = setReplies.error ?? remove.error ?? unpublish.error;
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
            article
              ? {
                  key: "unpublish",
                  label: t("articles.unpublish"),
                  disabled: unpublish.isPending,
                }
              : {
                  key: "remove",
                  label: t("posts.remove.button"),
                  danger: true,
                  disabled: remove.isPending,
                },
          ],
          onClick: ({ key }) => {
            if (key === "edit") {
              if (article) void navigate(articleEditPath(post.post_id));
              else onEdit?.();
            }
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
            if (key === "unpublish") {
              modal.confirm({
                title: t("articles.unpublishTitle"),
                content: t("articles.unpublishContent"),
                okText: t("articles.unpublish"),
                cancelText: t("common.cancel"),
                onOk: () =>
                  unpublish.mutateAsync(post.post_id).then(() => {
                    void message.success(t("articles.unpublishDone"));
                    onRemoved?.();
                  }),
              });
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
          unpublish.reset();
        }}
      >
        <APIErrorAlert error={error} />
      </Modal>
    </>
  );
}
