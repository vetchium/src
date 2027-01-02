import { Alert, Flex, Typography } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Reply } from "typespec/hub/posts/replies";
import { ReplyForm } from "./ReplyForm";
import { type ReplyContext, replyLinkPath } from "./replyContext";

/** The id of the post page's reply field, which the reply icon focuses. */
export const postReplyFieldID = "reply-body-post";

/**
 * Why the viewer cannot reply to the post, or the author's reminder that only
 * they can (PST-UI-009, PST-UI-012). `undefined` when nothing needs saying.
 */
export function useReplyNote(
  ctx: ReplyContext,
  postAllowsReplies: boolean,
): { text?: string; blocks: boolean } | undefined {
  const { t } = useTranslation();
  // The label on the post already says why there is no composer.
  if (ctx.postHidden) return { blocks: true };
  if (ctx.blockedByOwner) {
    return { text: t("follows.blockedByThem"), blocks: true };
  }
  if (!ctx.canReply) return { text: t("posts.repliesClosed"), blocks: true };
  if (!postAllowsReplies) return { text: t("posts.repliesOff"), blocks: false };
  return undefined;
}

/**
 * The reply composer under the post on the post page. A posted reply is told
 * with a link to it, because it can sit far down the list (PST-UI-030).
 */
export function PostReplyComposer({
  ctx,
  allowReplies,
  ownerName,
  onPosted,
}: {
  ctx: ReplyContext;
  allowReplies: boolean;
  ownerName: string;
  onPosted: (posted: Reply) => void;
}) {
  const { t } = useTranslation();
  const note = useReplyNote(ctx, allowReplies);
  const [posted, setPosted] = useState<Reply>();
  const label = ctx.isPostOwner
    ? t(ctx.onArticle ? "posts.reply.boxOwnArticle" : "posts.reply.boxOwn")
    : t("posts.reply.boxReply", { name: ownerName });
  return (
    <Flex vertical gap="small">
      {note?.text ? (
        <Typography.Text type="secondary">{note.text}</Typography.Text>
      ) : null}
      {note?.blocks ? null : (
        <ReplyForm
          ctx={ctx}
          id={postReplyFieldID}
          context={label}
          onPosted={(reply) => {
            setPosted(reply);
            onPosted(reply);
          }}
        />
      )}
      {posted ? (
        <Alert
          type="success"
          showIcon
          title={t("posts.thread.posted")}
          action={
            <Link to={replyLinkPath(ctx, posted.reply_id)}>
              {t("posts.thread.viewIt")}
            </Link>
          }
        />
      ) : null}
    </Flex>
  );
}
