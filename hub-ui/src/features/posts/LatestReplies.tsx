import { Flex, Input, Typography, theme } from "antd";
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Post } from "typespec/hub/posts/posts";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { useMyInfoQuery } from "../profile/queries";
import { useReplyNote } from "./PostReplyComposer";
import { useLatestRepliesQuery, useProfileCards } from "./queries";
import { ReplyForm } from "./ReplyForm";
import { ReplyBranch, replyHandles } from "./ReplyThread";
import { type ReplyContext, replyContextOf } from "./replyContext";

/**
 * The one-line box under a card's replies. It grows into the reply form on
 * focus, and the reply icon focuses it (PST-UI-027).
 */
function ReplyBox({
  post,
  ctx,
  focusToken,
}: {
  post: Post;
  ctx: ReplyContext;
  focusToken: number;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const id = useId();
  useEffect(() => {
    if (focusToken > 0) setOpen(true);
  }, [focusToken]);
  const own = ctx.isPostOwner;
  const label = own
    ? t("posts.reply.boxOwn")
    : t("posts.reply.boxReply", { name: post.owner.display_name });
  if (open) {
    return (
      <ReplyForm
        ctx={ctx}
        id={`reply-box-${id}`}
        context={label}
        autoFocus
        onDone={() => setOpen(false)}
      />
    );
  }
  return (
    <Input
      placeholder={label}
      aria-label={label}
      onFocus={() => setOpen(true)}
    />
  );
}

/**
 * The newest replies of a post under its card, each with its first sub-reply,
 * then the reply box (PST-THR-012, PST-UI-027). The reply icon passes
 * `focusToken`, which opens the box.
 */
export function LatestReplies({
  post,
  focusToken,
}: {
  post: Post;
  focusToken: number;
}) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const { data: me } = useMyInfoQuery();
  const ctx = replyContextOf(post, me?.handle);
  const note = useReplyNote(ctx, post.allow_replies);
  const query = useLatestRepliesQuery(
    ctx.owner,
    post.post_id,
    post.reply_count > 0,
  );
  const replies = (query.data?.replies ?? []).filter(
    (reply) => reply.state !== "placeholder",
  );
  const cards = useProfileCards(replyHandles(replies));
  // reply_count counts sub-replies too, so the page holds what the card
  // does not show.
  const shown = replies.reduce(
    (sum, reply) =>
      sum +
      1 +
      (reply.sub_replies ?? []).filter((sub) => sub.state !== "placeholder")
        .length,
    0,
  );
  const hidden = query.isSuccess ? Math.max(0, post.reply_count - shown) : 0;
  return (
    <Flex vertical gap="small">
      {replies.length > 0 || query.isError ? (
        <Flex
          vertical
          gap="small"
          style={{
            paddingInlineStart: token.padding,
            borderInlineStart: `2px solid ${token.colorBorderSecondary}`,
          }}
        >
          {query.isError ? <APIErrorAlert error={query.error} /> : null}
          {replies.map((reply) => (
            <ReplyBranch
              key={reply.reply_id}
              reply={reply}
              ctx={ctx}
              cards={cards.data ?? new Map()}
              manage={false}
              compact
              canExpand={false}
            />
          ))}
        </Flex>
      ) : null}
      {hidden > 0 ? (
        <Link to={`/u/${ctx.owner}/posts/${post.post_id}`}>
          {t("posts.thread.viewMore", { count: hidden })}
        </Link>
      ) : null}
      {note ? (
        <Typography.Text type="secondary">{note.text}</Typography.Text>
      ) : null}
      {note?.blocks ? null : (
        <ReplyBox post={post} ctx={ctx} focusToken={focusToken} />
      )}
    </Flex>
  );
}
