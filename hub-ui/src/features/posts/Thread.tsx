import { CommentOutlined, EllipsisOutlined } from "@ant-design/icons";
import {
  Alert,
  App,
  Button,
  Card,
  Dropdown,
  Flex,
  Form,
  Input,
  Tag,
  Tooltip,
  Typography,
  theme,
} from "antd";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isBody, MaxBodyLength, type Post } from "typespec/hub/posts/posts";
import type { Reply } from "typespec/hub/posts/replies";
import type { ProfileCard } from "typespec/hub/profile/cards";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { DotList } from "../../components/common/DotList";
import { ProfileAvatar } from "../../components/common/ProfileAvatar";
import { OperationStillPendingError } from "../applications/actions";
import {
  useEditReplyMutation,
  useHideReplyMutation,
  useLocateReply,
  useProfileCards,
  useRemoveReplyMutation,
  useRepliesQuery,
  useReplyMutation,
} from "./queries";
import { insideEditWindow, relativeTime } from "./time";

interface ThreadContext {
  owner: string;
  postID: string;
  /** The handle of the signed-in user. */
  viewer: string | undefined;
  isPostOwner: boolean;
  /** False for everyone but the post owner when replies are off (PST-UI-009). */
  canReply: boolean;
  /** The post owner blocked the viewer: no replying, no editing (PST-UI-012). */
  blockedByOwner: boolean;
  /** The reply a link names; the thread scrolls to it and highlights it. */
  focusID: string | undefined;
  /** The parent of the focused reply, or `null` when it is top-level. */
  focusParent: string | null | undefined;
}

/** A composer for a reply to the post or to a top-level reply (PST-RPL-002). */
function ReplyComposer({
  ctx,
  parentReplyID,
  onDone,
}: {
  ctx: ThreadContext;
  parentReplyID?: string;
  onDone?: () => void;
}) {
  const { t } = useTranslation();
  const reply = useReplyMutation();
  const [body, setBody] = useState("");
  const id = `reply-body-${parentReplyID ?? "post"}`;
  const size = [...body].length;
  return (
    <Form
      layout="vertical"
      onFinish={() =>
        reply.mutate(
          {
            owner: ctx.owner,
            post_id: ctx.postID,
            ...(parentReplyID !== undefined && {
              parent_reply_id: parentReplyID,
            }),
            body,
          },
          {
            onSuccess: () => {
              setBody("");
              onDone?.();
            },
          },
        )
      }
    >
      <Flex vertical gap="small">
        <Form.Item
          label={t("posts.thread.composerLabel")}
          htmlFor={id}
          style={{ marginBottom: 0 }}
        >
          <Input.TextArea
            id={id}
            value={body}
            rows={3}
            onChange={(event) => setBody(event.target.value)}
          />
        </Form.Item>
        <Typography.Text type={size > MaxBodyLength ? "danger" : "secondary"}>
          {t("posts.composer.counter", { count: size, max: MaxBodyLength })}
        </Typography.Text>
        <Flex gap="small">
          <Button
            type="primary"
            htmlType="submit"
            loading={reply.isPending}
            disabled={!isBody(body.trim())}
          >
            {t("posts.thread.submit")}
          </Button>
          {onDone ? (
            <Button onClick={onDone}>{t("common.cancel")}</Button>
          ) : null}
        </Flex>
        {reply.error instanceof OperationStillPendingError ? (
          <Alert type="info" showIcon title={t("posts.thread.stillPending")} />
        ) : (
          <APIErrorAlert error={reply.error} />
        )}
      </Flex>
    </Form>
  );
}

/** The reply composer under the post, hidden when replies are closed. */
function PostReplyComposer({ ctx }: { ctx: ThreadContext }) {
  const { t } = useTranslation();
  if (ctx.blockedByOwner) {
    return (
      <Typography.Text type="secondary">
        {t("follows.blockedByThem")}
      </Typography.Text>
    );
  }
  if (!ctx.canReply) {
    return (
      <Typography.Text type="secondary">
        {t("posts.repliesClosed")}
      </Typography.Text>
    );
  }
  return <ReplyComposer ctx={ctx} />;
}

function EditReplyForm({
  reply,
  onDone,
}: {
  reply: Reply;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const edit = useEditReplyMutation();
  const [body, setBody] = useState(reply.body ?? "");
  const size = [...body].length;
  const id = `reply-edit-${reply.reply_id}`;
  return (
    <Form
      layout="vertical"
      onFinish={() =>
        edit.mutate(
          { reply_id: reply.reply_id, body, revision: reply.revision },
          { onSuccess: onDone },
        )
      }
    >
      <Flex vertical gap="small">
        <Form.Item
          label={t("posts.thread.editLabel")}
          htmlFor={id}
          style={{ marginBottom: 0 }}
        >
          <Input.TextArea
            id={id}
            value={body}
            rows={3}
            onChange={(event) => setBody(event.target.value)}
          />
        </Form.Item>
        <Typography.Text type={size > MaxBodyLength ? "danger" : "secondary"}>
          {t("posts.composer.counter", { count: size, max: MaxBodyLength })}
        </Typography.Text>
        <Flex gap="small">
          <Button
            type="primary"
            htmlType="submit"
            loading={edit.isPending}
            disabled={!isBody(body.trim())}
          >
            {t("posts.edit.save")}
          </Button>
          <Button onClick={onDone}>{t("common.cancel")}</Button>
        </Flex>
        <APIErrorAlert error={edit.error} />
      </Flex>
    </Form>
  );
}

function ReplyActions({
  reply,
  ctx,
  top,
  parentBlocked,
  onEdit,
  onReply,
}: {
  reply: Reply;
  ctx: ThreadContext;
  top: boolean;
  /** The author of the reply above this sub-reply blocked the viewer. */
  parentBlocked: boolean;
  onEdit: () => void;
  onReply: () => void;
}) {
  const { t } = useTranslation();
  const { message, modal } = App.useApp();
  const remove = useRemoveReplyMutation();
  const hide = useHideReplyMutation();
  const own = ctx.viewer !== undefined && ctx.viewer === reply.author_handle;
  const placeholder = reply.state === "placeholder";
  // Edit controls show only inside the 30-minute window (PST-UI-005).
  const editable = own && !placeholder && insideEditWindow(reply.created_at);
  // A block freezes the blocked user's replies on the owner's post and below
  // the blocker's replies (PST-REL-003, PST-UI-012).
  const frozen = ctx.blockedByOwner || parentBlocked;
  const canEdit = editable && !frozen;
  const canHide = ctx.isPostOwner && reply.state === "live";
  const canUnhide = ctx.isPostOwner && reply.state === "hidden";
  const replyBlocked = ctx.blockedByOwner || reply.blocked_by_author;
  const canReplyTo =
    top && ctx.canReply && reply.state === "live" && !replyBlocked;
  // The line above the thread already says the post owner blocked the viewer;
  // a reply says it only for its own author's block (PST-UI-012).
  const refused =
    !ctx.blockedByOwner &&
    ((top && ctx.canReply && reply.state === "live" && replyBlocked) ||
      (editable && frozen));
  const menuItems = [
    ...(canEdit ? [{ key: "edit", label: t("posts.edit.button") }] : []),
    ...(canHide ? [{ key: "hide", label: t("posts.thread.hide") }] : []),
    ...(canUnhide ? [{ key: "unhide", label: t("posts.thread.unhide") }] : []),
    ...(own && !placeholder
      ? [{ key: "remove", label: t("posts.remove.button"), danger: true }]
      : []),
  ];
  return (
    <Flex vertical gap="small">
      {refused ? (
        <Typography.Text type="secondary">
          {t("follows.blockedByThem")}
        </Typography.Text>
      ) : null}
      <Flex gap="small" align="center">
        {canReplyTo ? (
          <Tooltip title={t("posts.thread.reply")}>
            <Button
              type="text"
              size="small"
              icon={<CommentOutlined />}
              aria-label={t("posts.thread.reply")}
              onClick={onReply}
            />
          </Tooltip>
        ) : null}
        {menuItems.length > 0 ? (
          <Dropdown
            trigger={["click"]}
            menu={{
              items: menuItems,
              onClick: ({ key }) => {
                if (key === "edit") onEdit();
                if (key === "remove") {
                  modal.confirm({
                    title: t("posts.thread.removeTitle"),
                    content: t("posts.thread.removeContent"),
                    okText: t("posts.remove.button"),
                    cancelText: t("common.cancel"),
                    okButtonProps: { danger: true },
                    onOk: () =>
                      remove
                        .mutateAsync(reply.reply_id)
                        .then(
                          () => void message.success(t("posts.thread.removed")),
                        ),
                  });
                }
                if (key === "hide" || key === "unhide") {
                  hide.mutate({
                    hide: key === "hide",
                    post_id: reply.post_id,
                    reply_id: reply.reply_id,
                  });
                }
              },
            }}
          >
            <Button
              type="text"
              size="small"
              icon={<EllipsisOutlined />}
              aria-label={t("posts.thread.menu")}
              aria-haspopup="menu"
            />
          </Dropdown>
        ) : null}
      </Flex>
      <APIErrorAlert error={remove.error ?? hide.error} />
    </Flex>
  );
}

/** The vertical line that marks one level of a thread, as Reddit draws it. */
function ThreadLine({ children }: { children: ReactNode }) {
  const { token } = theme.useToken();
  return (
    <div
      style={{
        marginInlineStart: token.marginSM,
        paddingInlineStart: token.paddingXXS,
        borderInlineStart: `2px solid ${token.colorBorder}`,
      }}
    >
      {children}
    </div>
  );
}

function ReplyItem({
  reply,
  card,
  ctx,
  top,
  parentBlocked,
}: {
  reply: Reply;
  card: ProfileCard | undefined;
  ctx: ThreadContext;
  top: boolean;
  parentBlocked: boolean;
}) {
  const { t, i18n } = useTranslation();
  const { token } = theme.useToken();
  const [editing, setEditing] = useState(false);
  const [composing, setComposing] = useState(false);
  const focused = ctx.focusID === reply.reply_id;
  const [expanded, setExpanded] = useState(false);
  const holdsFocus = top && ctx.focusParent === reply.reply_id;
  useEffect(() => {
    if (holdsFocus) setExpanded(true);
  }, [holdsFocus]);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (focused) ref.current?.scrollIntoView({ block: "center" });
  }, [focused]);
  const placeholder = reply.state === "placeholder";
  const when = relativeTime(i18n.language, reply.created_at);
  return (
    <div ref={ref} id={`reply-${reply.reply_id}`}>
      <Card
        size="small"
        variant="borderless"
        styles={{
          root: { background: "transparent", boxShadow: "none" },
          body: focused ? { background: token.colorPrimaryBg } : undefined,
        }}
      >
        <Flex gap="middle" align="start">
          {placeholder ? null : (
            <ProfileAvatar
              size={32}
              displayName={card?.display_name ?? reply.author_handle}
              src={card?.picture_url}
              alt={t("posts.pictureAlt", {
                name: card?.display_name ?? reply.author_handle,
              })}
            />
          )}
          <Flex vertical gap="small" style={{ flex: 1, minWidth: 0 }}>
            {placeholder ? (
              <Typography.Text type="secondary">
                {t("posts.thread.unavailable")}
              </Typography.Text>
            ) : (
              <>
                <DotList>
                  <Link to={`/u/${reply.author_handle}`}>
                    <Typography.Text strong>
                      {card?.display_name ?? `@${reply.author_handle}`}
                    </Typography.Text>
                  </Link>
                  <time dateTime={reply.created_at}>{when}</time>
                  {reply.edited ? <Tag>{t("posts.edited")}</Tag> : null}
                  {reply.state === "hidden" ? (
                    <Tag>
                      {ctx.isPostOwner
                        ? t("posts.thread.hiddenLabel")
                        : t("posts.thread.hidden")}
                    </Tag>
                  ) : null}
                </DotList>
                {editing ? (
                  <EditReplyForm
                    reply={reply}
                    onDone={() => setEditing(false)}
                  />
                ) : (
                  <Typography.Paragraph
                    style={{
                      marginBottom: 0,
                      whiteSpace: "pre-wrap",
                      overflowWrap: "anywhere",
                    }}
                  >
                    {reply.body}
                  </Typography.Paragraph>
                )}
              </>
            )}
            {editing ? null : (
              <ReplyActions
                reply={reply}
                ctx={ctx}
                top={top}
                parentBlocked={parentBlocked}
                onEdit={() => setEditing(true)}
                onReply={() => setComposing(true)}
              />
            )}
            {composing ? (
              <ReplyComposer
                ctx={ctx}
                parentReplyID={reply.reply_id}
                onDone={() => {
                  setComposing(false);
                  setExpanded(true);
                }}
              />
            ) : null}
            {top && reply.child_count > 0 ? (
              <div>
                <Button
                  type="link"
                  size="small"
                  style={{ paddingInline: 0 }}
                  aria-expanded={expanded}
                  onClick={() => setExpanded(!expanded)}
                >
                  {expanded
                    ? t("posts.thread.hideReplies")
                    : t("posts.thread.showReplies", {
                        count: reply.child_count,
                      })}
                </Button>
              </div>
            ) : null}
            {top && expanded ? (
              <ThreadLine>
                <ReplyList
                  ctx={ctx}
                  parent={reply.reply_id}
                  parentBlocked={reply.blocked_by_author}
                />
              </ThreadLine>
            ) : null}
          </Flex>
        </Flex>
      </Card>
    </div>
  );
}

/**
 * The reply a list starts at for a reply link (PST-THR-009): the focused
 * reply or its parent at the top, and the focused reply in its parent's list.
 */
function startOf(ctx: ThreadContext, parent: string | undefined) {
  if (ctx.focusParent === undefined) return undefined;
  if (parent === undefined) return ctx.focusParent ?? ctx.focusID;
  return ctx.focusParent === parent ? ctx.focusID : undefined;
}

/** One list of replies with Load more. */
function ReplyList({
  ctx,
  parent,
  parentBlocked = false,
}: {
  ctx: ThreadContext;
  parent?: string;
  parentBlocked?: boolean;
}) {
  const { t } = useTranslation();
  const query = useRepliesQuery(
    ctx.owner,
    ctx.postID,
    parent,
    startOf(ctx, parent),
  );
  const replies = query.data?.pages.flatMap((page) => page.replies) ?? [];
  const cards = useProfileCards(
    replies
      .filter((r) => r.state !== "placeholder")
      .map((r) => r.author_handle),
  );
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = query;
  return (
    <Flex vertical gap="small">
      {query.isError ? <APIErrorAlert error={query.error} /> : null}
      {query.isPending ? (
        <Typography.Text>{t("posts.thread.loading")}</Typography.Text>
      ) : null}
      {query.isSuccess && replies.length === 0 && parent === undefined ? (
        <Typography.Text type="secondary">
          {t("posts.thread.empty")}
        </Typography.Text>
      ) : null}
      {replies.map((reply) => (
        <ReplyItem
          key={reply.reply_id}
          reply={reply}
          card={cards.data?.get(reply.author_handle)}
          ctx={ctx}
          top={parent === undefined}
          parentBlocked={parentBlocked}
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
  owner,
  viewer,
  focusID,
}: {
  post: Post;
  owner: string;
  viewer: string | undefined;
  focusID: string | undefined;
}) {
  const { t } = useTranslation();
  const locate = useLocateReply(owner, post.post_id, focusID);
  const focusParent =
    locate.isSuccess && locate.data !== false ? locate.data : undefined;
  const located = focusParent !== undefined;
  const ctx: ThreadContext = {
    owner,
    postID: post.post_id,
    viewer,
    isPostOwner: viewer !== undefined && viewer === post.owner.handle,
    blockedByOwner: post.blocked_by_owner,
    canReply:
      post.allow_replies ||
      (viewer !== undefined && viewer === post.owner.handle),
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
          <ReplyList ctx={ctx} />
        </ThreadLine>
      )}
      <PostReplyComposer ctx={ctx} />
    </Flex>
  );
}
