import { Alert, Button, Flex, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { ListPostKind } from "typespec/hub/posts/posts";
import type { HubHandle } from "typespec/hub/types";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { PostNames } from "./names";
import { OwnerComposer } from "./OwnerComposer";
import { PostCard } from "./PostCard";
import { usePostsQuery } from "./queries";

/** The Posts tab of a profile (PST-POS-011, PST-BLK-005), and with a kind its
 * Articles tab (ART-RD-006). */
export function PostsTab({
  handle,
  isOwner,
  kind,
}: {
  handle: HubHandle;
  isOwner: boolean;
  kind?: ListPostKind;
}) {
  const { t } = useTranslation();
  const posts = usePostsQuery(handle, true, kind);
  const list = posts.data?.pages.flatMap((page) => page.posts) ?? [];
  const muted = posts.data?.pages[0]?.muted === true;
  return (
    <PostNames posts={list}>
      <Flex vertical gap="middle">
        {isOwner && kind === undefined ? <OwnerComposer /> : null}
        {posts.isError ? <APIErrorAlert error={posts.error} /> : null}
        {posts.isPending ? (
          <Typography.Text>{t("posts.loading")}</Typography.Text>
        ) : null}
        {muted ? (
          <Alert type="info" showIcon title={t("posts.muted")} />
        ) : posts.isSuccess && list.length === 0 && !posts.hasNextPage ? (
          <Flex vertical align="start" gap="small">
            <Typography.Text type="secondary">
              {t(kind === undefined ? "posts.empty" : "articles.profileEmpty")}
            </Typography.Text>
            {kind === "article" && isOwner ? (
              <Link to="/articles">{t("articles.writeLink")}</Link>
            ) : null}
          </Flex>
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
