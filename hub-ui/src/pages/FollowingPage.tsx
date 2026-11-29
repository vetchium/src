import { App, Breadcrumb, Button, Flex, List, Tag, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { ProfileAvatar } from "../components/common/ProfileAvatar";
import {
  useFollowingQuery,
  useUnfollowMutation,
} from "../features/follows/queries";
import { useProfileCards } from "../features/posts/queries";

/** The users the signed-in user follows. Only the user sees it (PST-FOL-012). */
export function FollowingPage() {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const query = useFollowingQuery();
  const unfollow = useUnfollowMutation();
  const users = query.data?.pages.flatMap((page) => page.users) ?? [];
  // Handles render at once; names and pictures follow when the cards arrive.
  const cards = useProfileCards(users.map((user) => user.handle)).data;
  return (
    <Flex vertical gap="large">
      <title>{t("follows.page.documentTitle")}</title>
      <Breadcrumb
        items={[
          { title: <Link to="/timeline">{t("navigation.timeline")}</Link> },
          { title: t("follows.page.title") },
        ]}
      />
      <div>
        <Typography.Title level={1}>{t("follows.page.title")}</Typography.Title>
        <Typography.Text type="secondary">
          {t("follows.page.description")}
        </Typography.Text>
      </div>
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
