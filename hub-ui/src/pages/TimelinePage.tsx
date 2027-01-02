import { Button, Empty, Flex, Skeleton, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { planIncludes, SilverTier } from "typespec/hub/subscriptions/plans";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { ItemList } from "../components/common/ItemList";
import { PostNames } from "../features/posts/names";
import { OwnerComposer } from "../features/posts/OwnerComposer";
import { PostCard } from "../features/posts/PostCard";
import { useTimelineQuery } from "../features/posts/queries";
import { useMySubscriptionQuery } from "../features/subscriptions/queries";

/**
 * The signed-in user's own posts and quotes and those of the users they
 * follow, with the composer on top (PST-UI-008, PST-TL-001). A page can be
 * short, so Load more shows while a next key exists, and the page never says
 * that a region did not answer (PST-TL-006).
 */
export function TimelinePage() {
  const { t } = useTranslation();
  const subscription = useMySubscriptionQuery();
  const timeline = useTimelineQuery();
  const pages = timeline.data?.pages ?? [];
  const list = pages.flatMap((page) => page.posts);
  const canPost =
    subscription.data !== undefined &&
    planIncludes(subscription.data.plan_oid, SilverTier);
  return (
    <PostNames posts={list}>
      <Flex vertical gap="large">
        <title>{t("timeline.documentTitle")}</title>
        <OwnerComposer />
        {timeline.isError ? <APIErrorAlert error={timeline.error} /> : null}
        {timeline.isPending ? (
          <Skeleton active aria-label={t("timeline.loading")} />
        ) : null}
        {timeline.isSuccess && list.length === 0 && !timeline.hasNextPage ? (
          <Empty
            description={
              <Flex vertical>
                <Typography.Text>{t("timeline.empty.title")}</Typography.Text>
                {canPost ? (
                  <Typography.Text type="secondary">
                    {t("timeline.empty.composer")}
                  </Typography.Text>
                ) : null}
              </Flex>
            }
          />
        ) : list.length > 0 ? (
          <ItemList gap="large">
            {list.map((post) => (
              <PostCard
                key={`${post.post_id}:${post.repeated_by?.repeated_at ?? ""}`}
                post={post}
              />
            ))}
          </ItemList>
        ) : null}
        {timeline.hasNextPage ? (
          <Flex justify="center">
            <Button
              loading={timeline.isFetchingNextPage}
              onClick={() => void timeline.fetchNextPage()}
            >
              {t("posts.more")}
            </Button>
          </Flex>
        ) : null}
      </Flex>
    </PostNames>
  );
}
