import { Flex, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { ReplyForm } from "./ReplyForm";
import type { ReplyContext } from "./replyContext";

/** The id of the post page's reply field, which the reply icon focuses. */
export const postReplyFieldID = "reply-body-post";

/**
 * Why the viewer cannot reply to the post, or the author's reminder that only
 * they can (PST-UI-009, PST-UI-012). `undefined` when nothing needs saying.
 */
export function useReplyNote(
  ctx: ReplyContext,
  postAllowsReplies: boolean,
): { text: string; blocks: boolean } | undefined {
  const { t } = useTranslation();
  if (ctx.blockedByOwner) {
    return { text: t("follows.blockedByThem"), blocks: true };
  }
  if (!ctx.canReply) return { text: t("posts.repliesClosed"), blocks: true };
  if (!postAllowsReplies) return { text: t("posts.repliesOff"), blocks: false };
  return undefined;
}

/** The reply composer under the post on the post page. */
export function PostReplyComposer({
  ctx,
  allowReplies,
}: {
  ctx: ReplyContext;
  allowReplies: boolean;
}) {
  const note = useReplyNote(ctx, allowReplies);
  return (
    <Flex vertical gap="small">
      {note ? (
        <Typography.Text type="secondary">{note.text}</Typography.Text>
      ) : null}
      {note?.blocks ? null : <ReplyForm ctx={ctx} id={postReplyFieldID} />}
    </Flex>
  );
}
