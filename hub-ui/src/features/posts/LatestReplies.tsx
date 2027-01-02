import { Flex, Input, Typography, theme } from "antd";
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Post } from "typespec/hub/posts/posts";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { NewTabLink } from "../../components/common/NewTabLink";
import { useMyInfoQuery } from "../profile/queries";
import { useReplyNote } from "./PostReplyComposer";
import { useLatestRepliesQuery, useProfileCards } from "./queries";
import { ReplyForm } from "./ReplyForm";
import { ReplyBranch, replyHandles } from "./ReplyThread";
import { type ReplyContext, replyContextOf } from "./replyContext";

/**
 * The one-line box under a card's replies. A click, a key press, or the reply
 * icon grows it into the reply form; an empty form shrinks back when focus
 * leaves it (PST-UI-027).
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
  // The key that opened the box is the first letter of the reply.
  const [seed, setSeed] = useState("");
  const id = useId();
  useEffect(() => {
    if (focusToken > 0) setOpen(true);
  }, [focusToken]);
  const own = ctx.isPostOwner;
  const label = own
    ? t(ctx.onArticle ? "posts.reply.boxOwnArticle" : "posts.reply.boxOwn")
    : t("posts.reply.boxReply", { name: post.owner.display_name });
  if (open) {
    return (
      <ReplyForm
        ctx={ctx}
        id={`reply-box-${id}`}
        context={label}
        initialBody={seed}
        autoFocus
        onLeaveEmpty={() => {
          setOpen(false);
          setSeed("");
        }}
        onDone={() => {
          setOpen(false);
          setSeed("");
        }}
      />
    );
  }
  return (
    <Input
      placeholder={label}
      aria-label={label}
      onClick={() => setOpen(true)}
      onKeyDown={(event) => {
        if (event.ctrlKey || event.metaKey || event.altKey) return;
        if (event.key.length === 1) {
          event.preventDefault();
          setSeed(event.key);
          setOpen(true);
        } else if (event.key === "Enter") {
          event.preventDefault();
          setOpen(true);
        }
      }}
    />
  );
}

/**
 * The 10 newest replies of a post under its card, each with its 2 newest
 * sub-replies, then the link "Load more replies" to the post page in a new tab
 * and the reply box (PST-THR-012, PST-UI-027). The reply icon passes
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
  const [posted, setPosted] = useState<string[]>([]);
  // reply_count counts sub-replies too, so the page holds what the card does
  // not show, posted replies included (PST-THR-012).
  const shownIDs = new Set([
    ...replies.flatMap((reply) => [
      reply.reply_id,
      ...(reply.sub_replies ?? [])
        .filter((sub) => sub.state !== "placeholder")
        .map((sub) => sub.reply_id),
    ]),
    ...posted,
  ]);
  const showAll = query.isSuccess && post.reply_count > shownIDs.size;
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
              onPosted={(added) => setPosted((now) => [...now, added.reply_id])}
            />
          ))}
        </Flex>
      ) : null}
      {showAll ? (
        <NewTabLink
          href={`/u/${ctx.owner}/posts/${post.post_id}`}
          label={t("posts.thread.loadMoreRepliesLabel")}
        >
          {t("posts.thread.loadMoreReplies")}{" "}
        </NewTabLink>
      ) : null}
      {note?.text ? (
        <Typography.Text type="secondary">{note.text}</Typography.Text>
      ) : null}
      {note?.blocks ? null : (
        <ReplyBox post={post} ctx={ctx} focusToken={focusToken} />
      )}
    </Flex>
  );
}
