import { Alert, Button, Flex, Typography } from "antd";
import { useTranslation } from "react-i18next";
import type { HubHandle } from "typespec/hub/types";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { PostNames } from "./names";
import { OwnerComposer } from "./OwnerComposer";
import { PostCard } from "./PostCard";
import { usePostsQuery } from "./queries";

/** The Posts tab of a profile (PST-POS-011, PST-BLK-005). */
export function PostsTab({
  handle,
  isOwner,
}: {
  handle: HubHandle;
  isOwner: boolean;
}) {
  const { t } = useTranslation();
  const posts = usePostsQuery(handle, true);
  const list = posts.data?.pages.flatMap((page) => page.posts) ?? [];
  const muted = posts.data?.pages[0]?.muted === true;
  return (
    <PostNames posts={list}>
      <Flex vertical gap="middle">
        {isOwner ? <OwnerComposer /> : null}
        {posts.isError ? <APIErrorAlert error={posts.error} /> : null}
        {posts.isPending ? (
          <Typography.Text>{t("posts.loading")}</Typography.Text>
        ) : null}
        {muted ? (
          <Alert type="info" showIcon title={t("posts.muted")} />
        ) : posts.isSuccess && list.length === 0 && !posts.hasNextPage ? (
          <Typography.Text type="secondary">{t("posts.empty")}</Typography.Text>
        ) : (
          list.map((post) => (
            <PostCard
              key={`${post.post_id}:${post.repeated_by?.repeated_at ?? ""}`}
              post={post}
            />
          ))
        )}
        {posts.hasNextPage ? (
          <Flex justify="center">
            <Button
              loading={posts.isFetchingNextPage}
              onClick={() => void posts.fetchNextPage()}
            >
              {t("posts.more")}
            </Button>
          </Flex>
        ) : null}
      </Flex>
    </PostNames>
  );
}
