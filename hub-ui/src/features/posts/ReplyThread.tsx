import { CommentOutlined, EllipsisOutlined } from "@ant-design/icons";
import {
  App,
  Button,
  Card,
  Dropdown,
  Flex,
  Form,
  Input,
  Tag,
  Typography,
  theme,
} from "antd";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { ReportTarget } from "typespec/hub/moderation/moderation";
import { isBody, MaxBodyLength } from "typespec/hub/posts/posts";
import type { Reply } from "typespec/hub/posts/replies";
import type { ProfileCard } from "typespec/hub/profile/cards";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { DotList } from "../../components/common/DotList";
import { ProfileAvatar } from "../../components/common/ProfileAvatar";
import { ModerationLabel } from "../moderation/ModerationLabel";
import { ReportDialog } from "../moderation/ReportDialog";
import { replyReportTarget } from "../moderation/targets";
import { nameOf } from "./names";
import { QuietLink } from "./QuietLink";
import {
  useEditReplyMutation,
  useHideReplyMutation,
  useProfileCards,
  useRemoveReplyMutation,
  useRepliesQuery,
} from "./queries";
import { ReplyForm } from "./ReplyForm";
import { type ReplyContext, replyLinkPath } from "./replyContext";
import { insideEditWindow, relativeTime } from "./time";

export type Cards = ReadonlyMap<string, ProfileCard>;

/** Every handle that shows a name for these replies and their sub-replies. */
export function replyHandles(replies: readonly Reply[]): string[] {
  return replies
    .filter((reply) => reply.state !== "placeholder")
    .flatMap((reply) => [
      reply.author_handle,
      ...(reply.reply_to_handle ? [reply.reply_to_handle] : []),
      ...replyHandles(reply.sub_replies ?? []),
    ]);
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

/** Edit, Hide, Unhide, and Remove for the post page (PST-UI-005), and Report
 * on another user's reply (MOD-UI-001). */
function ReplyMenu({
  reply,
  items,
  reportTarget,
  onEdit,
}: {
  reply: Reply;
  items: { key: string; label: string; danger?: boolean }[];
  reportTarget: ReportTarget | undefined;
  onEdit: () => void;
}) {
  const { t } = useTranslation();
  const { message, modal } = App.useApp();
  const remove = useRemoveReplyMutation();
  const hide = useHideReplyMutation();
  const [reporting, setReporting] = useState(false);
  return (
    <>
      <Dropdown
        trigger={["click"]}
        menu={{
          items,
          onClick: ({ key }) => {
            if (key === "edit") onEdit();
            if (key === "report") setReporting(true);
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
      <APIErrorAlert error={remove.error ?? hide.error} />
      {reporting && reportTarget ? (
        <ReportDialog
          target={reportTarget}
          onClose={() => setReporting(false)}
        />
      ) : null}
    </>
  );
}

/** The vertical line that marks one level of a thread. */
export function ThreadLine({ children }: { children: ReactNode }) {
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

/**
 * One reply or sub-reply, on a post card and on the post page alike
 * (PST-UI-024 to PST-UI-026). `manage` adds Edit, Hide, Unhide, and Remove.
 */
export function ReplyItem({
  reply,
  ctx,
  cards,
  top,
  parentBlocked,
  manage,
  compact,
  onReplied,
  children,
}: {
  reply: Reply;
  ctx: ReplyContext;
  cards: Cards;
  top: boolean;
  /** The author of the reply above this sub-reply blocked the viewer. */
  parentBlocked: boolean;
  manage: boolean;
  compact: boolean;
  /** Called with the reply posted under this item. */
  onReplied?: (posted: Reply) => void;
  /** Sub-replies, under the form. */
  children?: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const { token } = theme.useToken();
  const [editing, setEditing] = useState(false);
  const [composing, setComposing] = useState(false);
  const focused = ctx.focusID === reply.reply_id;
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (focused) ref.current?.scrollIntoView({ block: "center" });
  }, [focused]);
  const placeholder = reply.state === "placeholder";
  const own = ctx.viewer !== undefined && ctx.viewer === reply.author_handle;
  const name = nameOf(cards, reply.author_handle);
  // A reply an administrator hid takes only Remove (MOD-PST-007).
  const moderated = reply.moderation !== undefined;
  // Edit controls show only inside the 30-minute window (PST-UI-005).
  const editable =
    manage &&
    own &&
    !placeholder &&
    !moderated &&
    insideEditWindow(reply.created_at);
  // A block freezes the blocked user's replies on the owner's post and below
  // the blocker's replies (PST-REL-003, PST-UI-012).
  const frozen = ctx.blockedByOwner || parentBlocked;
  const canEdit = editable && !frozen;
  const canHide =
    manage && ctx.isPostOwner && !moderated && reply.state === "live";
  const canUnhide =
    manage && ctx.isPostOwner && !moderated && reply.state === "hidden";
  const replyBlocked =
    ctx.blockedByOwner || reply.blocked_by_author || parentBlocked;
  const mayAnswer = ctx.canReply && !moderated && reply.state === "live";
  const reportTarget = replyReportTarget(reply, ctx.owner, ctx.viewer);
  // The line above the thread already says the post owner blocked the viewer;
  // a reply says it only for its own author's block, and for Edit below a
  // blocker's reply. A block by the author above hides Reply without text
  // (PST-UI-012).
  const refused =
    !ctx.blockedByOwner &&
    ((mayAnswer && reply.blocked_by_author) || (editable && frozen));
  const menuItems = [
    ...(canEdit ? [{ key: "edit", label: t("posts.edit.button") }] : []),
    ...(canHide ? [{ key: "hide", label: t("posts.thread.hide") }] : []),
    ...(canUnhide ? [{ key: "unhide", label: t("posts.thread.unhide") }] : []),
    ...(manage && own && !placeholder
      ? [{ key: "remove", label: t("posts.remove.button"), danger: true }]
      : []),
    ...(reportTarget
      ? [{ key: "report", label: t("moderation.report.action") }]
      : []),
  ];
  const parentID = top ? reply.reply_id : reply.parent_reply_id;
  const answerable = mayAnswer && !replyBlocked && parentID !== undefined;
  const context = own
    ? t("posts.thread.addingToYours")
    : t("posts.thread.replyingTo", { name });
  const target = reply.reply_to_handle;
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
              size={compact ? 24 : 32}
              displayName={name}
              src={cards.get(reply.author_handle)?.picture_url}
              alt={t("posts.pictureAlt", { name })}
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
                    <Typography.Text
                      strong
                      style={{ fontSize: token.fontSizeSM }}
                    >
                      {name}
                    </Typography.Text>
                  </Link>
                  {reply.author_handle === ctx.owner ? (
                    <Tag color="blue">{t("posts.thread.author")}</Tag>
                  ) : null}
                  <QuietLink to={replyLinkPath(ctx, reply.reply_id)}>
                    <time dateTime={reply.created_at}>
                      {relativeTime(i18n.language, reply.created_at)}
                    </time>
                  </QuietLink>
                  {reply.edited ? <Tag>{t("posts.edited")}</Tag> : null}
                  {reply.state === "hidden" ? (
                    <Tag>
                      {ctx.isPostOwner
                        ? t("posts.thread.hiddenLabel")
                        : t("posts.thread.hidden")}
                    </Tag>
                  ) : null}
                </DotList>
                {target !== undefined && target !== reply.author_handle ? (
                  <Typography.Text
                    type="secondary"
                    style={{ fontSize: token.fontSizeSM }}
                  >
                    {target === ctx.viewer
                      ? t("posts.thread.replyingToYou")
                      : t("posts.thread.replyingTo", {
                          name: nameOf(cards, target),
                        })}
                  </Typography.Text>
                ) : null}
                {reply.moderation ? (
                  <ModerationLabel
                    reasonCode={reply.moderation.reason_code}
                    authorText={reply.moderation.author_text}
                  />
                ) : null}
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
              <Flex vertical gap="small">
                {refused ? (
                  <Typography.Text type="secondary">
                    {t("follows.blockedByThem")}
                  </Typography.Text>
                ) : null}
                <Flex gap="small" align="center">
                  {answerable ? (
                    <Button
                      type="text"
                      size="small"
                      icon={<CommentOutlined />}
                      aria-label={t("posts.thread.replyTo", { name })}
                      aria-expanded={composing}
                      onClick={() => setComposing(true)}
                    >
                      {t("posts.thread.reply")}
                    </Button>
                  ) : null}
                  {menuItems.length > 0 ? (
                    <ReplyMenu
                      reply={reply}
                      items={menuItems}
                      reportTarget={reportTarget}
                      onEdit={() => setEditing(true)}
                    />
                  ) : null}
                </Flex>
              </Flex>
            )}
            {composing && parentID !== undefined ? (
              <ReplyForm
                ctx={ctx}
                id={`reply-body-${reply.reply_id}`}
                parentReplyID={parentID}
                replyToReplyID={top ? undefined : reply.reply_id}
                context={context}
                autoFocus
                onDone={(posted) => {
                  setComposing(false);
                  if (posted) onReplied?.(posted);
                }}
              />
            ) : null}
            {children}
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
export function startOf(ctx: ReplyContext, parent: string | undefined) {
  if (ctx.focusParent === undefined) return undefined;
  if (parent === undefined) return ctx.focusParent ?? ctx.focusID;
  return ctx.focusParent === parent ? ctx.focusID : undefined;
}

/**
 * A list followed by the replies the viewer posted that it does not hold yet
 * (PST-UI-030).
 */
export function withPosted(
  replies: readonly Reply[],
  posted: readonly Reply[],
): Reply[] {
  const held = new Set(replies.map((reply) => reply.reply_id));
  return [...replies, ...posted.filter((reply) => !held.has(reply.reply_id))];
}

/** Every sub-reply of one reply, with Load more (PST-UI-028). */
function SubReplyList({
  ctx,
  cards,
  parent,
  parentBlocked,
  manage,
  compact,
  posted,
  onReplied,
}: {
  ctx: ReplyContext;
  cards: Cards;
  parent: string;
  parentBlocked: boolean;
  manage: boolean;
  compact: boolean;
  posted: readonly Reply[];
  onReplied: (posted: Reply) => void;
}) {
  const { t } = useTranslation();
  const query = useRepliesQuery(
    ctx.owner,
    ctx.postID,
    parent,
    startOf(ctx, parent),
  );
  const replies = query.data?.pages.flatMap((page) => page.replies) ?? [];
  const own = useProfileCards(replyHandles(replies));
  const merged: Cards = new Map([...cards, ...(own.data ?? [])]);
  return (
    <Flex vertical gap="small">
      {query.isError ? <APIErrorAlert error={query.error} /> : null}
      {query.isPending ? (
        <Typography.Text>{t("posts.thread.loading")}</Typography.Text>
      ) : null}
      {withPosted(replies, posted).map((reply) => (
        <ReplyItem
          key={reply.reply_id}
          reply={reply}
          ctx={ctx}
          cards={merged}
          top={false}
          parentBlocked={parentBlocked}
          manage={manage}
          compact={compact}
          onReplied={onReplied}
        />
      ))}
      {query.hasNextPage ? (
        <Flex justify="center">
          <Button
            loading={query.isFetchingNextPage}
            onClick={() => void query.fetchNextPage()}
          >
            {t("posts.more")}
          </Button>
        </Flex>
      ) : null}
    </Flex>
  );
}

/**
 * A top-level reply with its first sub-replies. On the post page "Show N more
 * replies" lists them all (PST-UI-028). A reply posted under the branch shows
 * at its end at once, in either view (PST-UI-030).
 */
export function ReplyBranch({
  reply,
  ctx,
  cards,
  manage,
  compact,
  canExpand,
  onPosted,
}: {
  reply: Reply;
  ctx: ReplyContext;
  cards: Cards;
  manage: boolean;
  compact: boolean;
  canExpand: boolean;
  /** Called with each reply posted under this branch. */
  onPosted?: (posted: Reply) => void;
}) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(false);
  const [posted, setPosted] = useState<Reply[]>([]);
  const postedCards = useProfileCards(replyHandles(posted));
  const named: Cards = new Map([...cards, ...(postedCards.data ?? [])]);
  const holdsFocus = ctx.focusParent === reply.reply_id;
  useEffect(() => {
    if (holdsFocus) setExpanded(true);
  }, [holdsFocus]);
  const first = (reply.sub_replies ?? []).filter(
    (sub) => sub.state !== "placeholder",
  );
  const shown = withPosted(first, posted);
  const more = Math.max(0, reply.child_count - shown.length);
  const addPosted = (added: Reply) => {
    setPosted((now) => withPosted(now, [added]));
    onPosted?.(added);
  };
  const toggle = (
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
          : t("posts.thread.showMore", { count: more })}
      </Button>
    </div>
  );
  return (
    <ReplyItem
      reply={reply}
      ctx={ctx}
      cards={named}
      top
      parentBlocked={false}
      manage={manage}
      compact={compact}
      onReplied={addPosted}
    >
      {canExpand && expanded ? toggle : null}
      {expanded ? (
        <ThreadLine>
          <SubReplyList
            ctx={ctx}
            cards={named}
            parent={reply.reply_id}
            parentBlocked={reply.blocked_by_author}
            manage={manage}
            compact={compact}
            posted={posted}
            onReplied={addPosted}
          />
        </ThreadLine>
      ) : shown.length > 0 ? (
        <ThreadLine>
          <Flex vertical gap="small">
            {shown.map((sub) => (
              <ReplyItem
                key={sub.reply_id}
                reply={sub}
                ctx={ctx}
                cards={named}
                top={false}
                parentBlocked={reply.blocked_by_author}
                manage={manage}
                compact={compact}
                onReplied={addPosted}
              />
            ))}
          </Flex>
        </ThreadLine>
      ) : null}
      {canExpand && !expanded && more > 0 ? toggle : null}
    </ReplyItem>
  );
}
