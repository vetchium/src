import type { UseInfiniteQueryResult } from "@tanstack/react-query";
import { App, Button, Card, Flex, List, Space, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { HubHandle } from "typespec/hub/types";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { ProfileAvatar } from "../components/common/ProfileAvatar";
import {
  useBlockActionMutation,
  useBlockedUsersQuery,
  useMutedUsersQuery,
} from "../features/blocks/queries";
import { useProfileCards } from "../features/posts/queries";

interface Row {
  handle: HubHandle;
  created_at: string;
}

function UserSection({
  kind,
  query,
}: {
  kind: "blocked" | "muted";
  query: UseInfiniteQueryResult<{ pages: { users: Row[] }[] }>;
}) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const undo = useBlockActionMutation(
    kind === "blocked" ? "unblock" : "unmute",
  );
  const users = query.data?.pages.flatMap((page) => page.users) ?? [];
  // Handles render at once; names and pictures follow when the cards arrive
  // (PST-BLK-007).
  const cards = useProfileCards(users.map((user) => user.handle)).data;
  return (
    <Card title={t(`blocks.${kind}Title`)}>
      <Space orientation="vertical" className="full-width">
        <Typography.Text type="secondary">
          {t(`blocks.${kind}Help`)}
        </Typography.Text>
        {query.isError ? <APIErrorAlert error={query.error} /> : null}
        <APIErrorAlert error={undo.error} />
        <List
          loading={query.isPending}
          dataSource={users}
          rowKey={(user) => user.handle}
          locale={{ emptyText: t(`blocks.${kind}Empty`) }}
          renderItem={(user) => (
            <List.Item>
              {/* The action wraps below a long handle instead of squeezing it
                  at phone width and in long locales. */}
              <Flex
                wrap
                gap="small"
                align="center"
                justify="space-between"
                className="full-width"
              >
                <Flex gap="middle" align="center" style={{ minWidth: 0 }}>
                  {cards?.get(user.handle) !== undefined ? (
                    <ProfileAvatar
                      size={40}
                      displayName={cards.get(user.handle)?.display_name ?? ""}
                      src={cards.get(user.handle)?.picture_url}
                    />
                  ) : null}
                  <Flex vertical style={{ minWidth: 0 }}>
                    <Link
                      to={`/u/${user.handle}`}
                      style={{ overflowWrap: "anywhere" }}
                    >
                      @{user.handle}
                    </Link>
                    <Typography.Text
                      type="secondary"
                      style={{ overflowWrap: "anywhere" }}
                    >
                      {cards?.get(user.handle)?.display_name}
                    </Typography.Text>
                  </Flex>
                </Flex>
                <Button
                  size="small"
                  loading={undo.isPending && undo.variables === user.handle}
                  disabled={undo.isPending}
                  aria-label={t(`blocks.${kind}Undo`, { handle: user.handle })}
                  onClick={() =>
                    undo.mutate(user.handle, {
                      onSuccess: () =>
                        void message.success(
                          t(`blocks.${kind}UndoDone`, { handle: user.handle }),
                        ),
                    })
                  }
                >
                  {t(`blocks.${kind}UndoLabel`)}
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
                  {t("blocks.more")}
                </Button>
              </Flex>
            ) : null
          }
        />
      </Space>
    </Card>
  );
}

export function BlocksPage() {
  const { t } = useTranslation();
  const blocked = useBlockedUsersQuery();
  const muted = useMutedUsersQuery();
  return (
    <Space orientation="vertical" size="large" className="full-width">
      <title>{t("blocks.documentTitle")}</title>
      <div>
        <Typography.Title level={1}>{t("blocks.title")}</Typography.Title>
        <Typography.Text type="secondary">
          {t("blocks.description")}
        </Typography.Text>
      </div>
      <UserSection kind="blocked" query={blocked} />
      <UserSection kind="muted" query={muted} />
    </Space>
  );
}
