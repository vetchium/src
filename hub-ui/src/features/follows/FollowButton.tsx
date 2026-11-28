import { App, Button, Flex, Tag, Typography } from "antd";
import { useTranslation } from "react-i18next";
import type { RelationshipState } from "typespec/hub/blocks/blocks";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { useBlockActionMutation } from "../blocks/queries";
import { useFollowMutation, useUnfollowMutation } from "./queries";

/**
 * Follow, Follow pending, or Unfollow for another user's profile, or the
 * reason the user cannot follow (PST-UI-011, PST-UI-012, PST-UI-013).
 */
export function FollowButton({
  handle,
  state,
}: {
  handle: string;
  state: RelationshipState;
}) {
  const { t } = useTranslation();
  const { message, modal } = App.useApp();
  const follow = useFollowMutation();
  const unfollow = useUnfollowMutation();
  const unblock = useBlockActionMutation("unblock");
  const send = () =>
    follow.mutate(
      { address: handle, current: state.follow },
      {
        onSuccess: (result) =>
          void message.success(
            t(
              result === "pending"
                ? "follows.followPendingDone"
                : "follows.followDone",
              { handle },
            ),
          ),
      },
    );
  const start = () => {
    if (!state.muted) {
      send();
      return;
    }
    modal.confirm({
      title: t("follows.unmuteDialog.title", { handle }),
      content: t("follows.unmuteDialog.content"),
      okText: t("follows.unmuteDialog.confirm"),
      cancelText: t("common.cancel"),
      onOk: send,
    });
  };
  const stop = () =>
    unfollow.mutate(handle, {
      onSuccess: () =>
        void message.success(t("follows.unfollowDone", { handle })),
    });
  const error = follow.error ?? unfollow.error ?? unblock.error;
  return (
    <Flex vertical gap="small" align="start">
      {state.blocked_by_them ? (
        <Typography.Text type="secondary">
          {t("follows.blockedByThem")}
        </Typography.Text>
      ) : state.blocked ? (
        <Flex gap="small" align="center" wrap>
          <Button disabled>{t("follows.follow")}</Button>
          <Typography.Text type="secondary">
            {t("follows.blockedByYou")}
          </Typography.Text>
          <Button
            loading={unblock.isPending}
            onClick={() =>
              unblock.mutate(handle, {
                onSuccess: () =>
                  void message.success(t("blocks.menu.unblocked", { handle })),
              })
            }
          >
            {t("blocks.menu.unblock")}
          </Button>
        </Flex>
      ) : state.follow === "none" ? (
        <Button type="primary" loading={follow.isPending} onClick={start}>
          {t("follows.follow")}
        </Button>
      ) : (
        <Flex gap="small" align="center" wrap>
          {state.follow === "pending" ? (
            <Tag>{t("follows.pending")}</Tag>
          ) : null}
          <Button loading={unfollow.isPending} onClick={stop}>
            {t("follows.unfollow")}
          </Button>
        </Flex>
      )}
      <APIErrorAlert error={error} />
    </Flex>
  );
}
