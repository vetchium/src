import { Alert, Button, Flex, Skeleton, Typography } from "antd";
import { useTranslation } from "react-i18next";
import type { Post } from "typespec/hub/posts/posts";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { PostNames } from "./names";
import { PostCard } from "./PostCard";
import { useQuotesQuery } from "./queries";

/** The quote posts of one post, newest first. */
export function QuotesList({ target }: { target: Post }) {
  const { t } = useTranslation();
  const quotes = useQuotesQuery(target.owner.handle, target.post_id, true);
  const list = quotes.data?.pages.flatMap((page) => page.posts) ?? [];
  const partial = quotes.data?.pages.some((page) => page.partial) === true;
  return (
    <PostNames posts={list}>
      <Flex vertical gap="middle">
        {quotes.isError ? <APIErrorAlert error={quotes.error} /> : null}
        {quotes.isPending ? <Skeleton active /> : null}
        {partial ? (
          <Alert type="warning" showIcon title={t("posts.quotes.partial")} />
        ) : null}
        {quotes.isSuccess && list.length === 0 ? (
          <Typography.Text type="secondary">
            {t("posts.quotes.empty")}
          </Typography.Text>
        ) : null}
        {list.map((quote) => (
          <PostCard
            key={`${quote.post_id}:${quote.repeated_by?.repeated_at ?? ""}`}
            post={quote}
            showEmbed={false}
          />
        ))}
        {quotes.hasNextPage ? (
          <Flex justify="center">
            <Button
              loading={quotes.isFetchingNextPage}
              onClick={() => void quotes.fetchNextPage()}
            >
              {t("posts.more")}
            </Button>
          </Flex>
        ) : null}
      </Flex>
    </PostNames>
  );
}
