import { Alert, Button, Flex, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Post } from "typespec/hub/posts/posts";
import type { Reply } from "typespec/hub/posts/replies";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { useLocateReply, useProfileCards, useRepliesQuery } from "./queries";
import {
  ReplyBranch,
  replyHandles,
  startOf,
  ThreadLine,
  withPosted,
} from "./ReplyThread";
import { type ReplyContext, replyContextOf } from "./replyContext";

/** The first sub-replies each reply of the post page carries (PST-UI-028). */
const pageSubReplies = 3;

/** One list of top-level replies with Load more. */
function ReplyList({
  ctx,
  posted,
}: {
  ctx: ReplyContext;
  posted: readonly Reply[];
}) {
  const { t } = useTranslation();
  const query = useRepliesQuery(
    ctx.owner,
    ctx.postID,
    undefined,
    startOf(ctx, undefined),
    pageSubReplies,
  );
  const loaded = query.data?.pages.flatMap((page) => page.replies) ?? [];
  const replies = withPosted(loaded, posted);
  const cards = useProfileCards(replyHandles(replies));
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = query;
  return (
    <Flex vertical gap="small">
      {query.isError ? <APIErrorAlert error={query.error} /> : null}
      {query.isPending ? (
        <Typography.Text>{t("posts.thread.loading")}</Typography.Text>
      ) : null}
      {query.isSuccess && replies.length === 0 ? (
        <Typography.Text type="secondary">
          {t("posts.thread.empty")}
        </Typography.Text>
      ) : null}
      {replies.map((reply) => (
        <ReplyBranch
          key={reply.reply_id}
          reply={reply}
          ctx={ctx}
          cards={cards.data ?? new Map()}
          manage
          compact={false}
          canExpand
        />
      ))}
      {hasNextPage ? (
        <Flex justify="center">
          <Button
            loading={isFetchingNextPage}
            onClick={() => void fetchNextPage()}
          >
            {t("posts.more")}
          </Button>
        </Flex>
      ) : null}
    </Flex>
  );
}

/** The replies of a post, with sub-replies, controls, and a focused reply. */
export function Thread({
  post,
  viewer,
  focusID,
  posted,
}: {
  post: Post;
  viewer: string | undefined;
  focusID: string | undefined;
  /** Top-level replies posted from the composer (PST-UI-030). */
  posted: readonly Reply[];
}) {
  const { t } = useTranslation();
  const owner = post.owner.handle;
  const locate = useLocateReply(owner, post.post_id, focusID);
  const focusParent =
    locate.isSuccess && locate.data !== false ? locate.data : undefined;
  const located = focusParent !== undefined;
  const ctx: ReplyContext = {
    ...replyContextOf(post, viewer),
    focusID,
    focusParent,
  };
  return (
    <Flex vertical gap="middle">
      {focusID !== undefined && locate.data === false ? (
        <Alert type="info" showIcon title={t("posts.thread.replyGone")} />
      ) : null}
      {locate.isError ? <APIErrorAlert error={locate.error} /> : null}
      {located ? (
        <Alert
          type="info"
          showIcon
          title={t("posts.thread.fromReply")}
          action={
            <Link to={`/u/${owner}/posts/${post.post_id}`}>
              {t("posts.thread.showAll")}
            </Link>
          }
        />
      ) : null}
      {focusID !== undefined && locate.isPending ? (
        <Typography.Text>{t("posts.thread.loading")}</Typography.Text>
      ) : (
        <ThreadLine>
          <ReplyList ctx={ctx} posted={posted} />
        </ThreadLine>
      )}
    </Flex>
  );
}
