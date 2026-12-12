import { App, Button, Flex, List, Tag, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { ProfileAvatar } from "../../components/common/ProfileAvatar";
import { useProfileCards } from "../posts/queries";
import { useFollowingQuery, useUnfollowMutation } from "./queries";

/**
 * The users the signed-in user follows. Only the user sees it (PST-FOL-012).
 * The profile's tab explains the list; the Following page, whose own sentence
 * does, shows how many users the list holds instead.
 */
export function FollowingTab({
  variant = "tab",
}: {
  variant?: "tab" | "page";
}) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const query = useFollowingQuery();
  const unfollow = useUnfollowMutation();
  const users = query.data?.pages.flatMap((page) => page.users) ?? [];
  // Handles render at once; names and pictures follow when the cards arrive.
  const cards = useProfileCards(users.map((user) => user.handle)).data;
  const count = query.data?.pages[0]?.following_count;
  return (
    <Flex vertical gap="middle">
      {variant === "tab" ? (
        <Typography.Text type="secondary">
          {t("follows.page.description")}
        </Typography.Text>
      ) : count !== undefined ? (
        <Typography.Text type="secondary">
          {t("follows.followingCount", { count })}
        </Typography.Text>
      ) : null}
      {query.isError ? <APIErrorAlert error={query.error} /> : null}
      <APIErrorAlert error={unfollow.error} />
      <List
        loading={query.isPending}
        dataSource={users}
        rowKey={(user) => user.handle}
        locale={{ emptyText: t("follows.page.empty") }}
        renderItem={(user) => (
          <List.Item>
            <Flex gap="middle" align="center" wrap className="full-width">
              {cards?.get(user.handle) !== undefined ? (
                <ProfileAvatar
                  size={40}
                  displayName={cards.get(user.handle)?.display_name ?? ""}
                  src={cards.get(user.handle)?.picture_url}
                />
              ) : null}
              <Flex vertical style={{ flex: "1 1 12rem", minWidth: 0 }}>
                <Flex gap="small" align="center" wrap>
                  <Link
                    to={`/u/${user.handle}`}
                    style={{ overflowWrap: "anywhere" }}
                  >
                    @{user.handle}
                  </Link>
                  {user.state === "pending" ? (
                    <Tag>{t("follows.pending")}</Tag>
                  ) : null}
                </Flex>
                <Typography.Text type="secondary">
                  {cards?.get(user.handle)?.display_name}
                </Typography.Text>
                {user.state === "pending" ? (
                  <Typography.Text type="secondary">
                    {t("follows.pendingHelp", { handle: user.handle })}
                  </Typography.Text>
                ) : null}
              </Flex>
              <Button
                size="small"
                loading={
                  unfollow.isPending && unfollow.variables === user.handle
                }
                disabled={unfollow.isPending}
                aria-label={t("follows.page.unfollowLabel", {
                  handle: user.handle,
                })}
                onClick={() =>
                  unfollow.mutate(user.handle, {
                    onSuccess: () =>
                      void message.success(
                        t("follows.unfollowDone", { handle: user.handle }),
                      ),
                  })
                }
              >
                {t("follows.unfollow")}
              </Button>
            </Flex>
          </List.Item>
        )}
        loadMore={
          query.hasNextPage ? (
            <Flex justify="center">
              <Button
                loading={query.isFetchingNextPage}
                onClick={() => void query.fetchNextPage()}
              >
                {t("posts.more")}
              </Button>
            </Flex>
          ) : null
        }
      />
    </Flex>
  );
}
