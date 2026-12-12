import { Card, Flex, Tag, Typography, theme } from "antd";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Post } from "typespec/hub/posts/posts";
import { DotList } from "../../components/common/DotList";
import { ProfileAvatar } from "../../components/common/ProfileAvatar";
import { useMyInfoQuery } from "../profile/queries";
import { LatestReplies } from "./LatestReplies";
import { PostEmbed } from "./PostEmbed";
import { PostOwnerMenu } from "./PostOwnerMenu";
import { PostTags } from "./PostTags";
import { ReplyButton } from "./ReplyButton";
import { ReshareMenu } from "./ReshareMenu";
import { relativeTime } from "./time";

/** Timestamps and counts, one step below the body text by the theme token. */
function Small({ children }: { children: ReactNode }) {
  const { token } = theme.useToken();
  return (
    <Typography.Text style={{ fontSize: token.fontSizeSM }}>
      {children}
    </Typography.Text>
  );
}

/**
 * One fixed-width slot per action, so Reply is always first and the re-share menu second
 * whatever a viewer may do. The count shows only above zero and links to the
 * list it counts when there is one.
 */
function ActionSlot({
  count,
  label,
  to,
  children,
}: {
  count: number;
  label: string;
  to?: string;
  children: ReactNode;
}) {
  return (
    <Flex align="center" gap="small" style={{ width: 72 }}>
      <Flex style={{ width: 24 }}>{children}</Flex>
      {count > 0 ? (
        <Small>
          {to ? (
            <Link to={to} aria-label={label}>
              {count}
            </Link>
          ) : (
            <Typography.Text type="secondary" aria-label={label}>
              {count}
            </Typography.Text>
          )}
        </Small>
      ) : null}
    </Flex>
  );
}

export function postPath(post: Post): string {
  return `/u/${post.owner.handle}/posts/${post.post_id}`;
}

/** One post: owner, time, plain-text words, and the counts (PST-POS-009). */
export function PostCard({
  post,
  link = true,
  showEmbed = true,
  onEdit,
  onRemoved,
  children,
}: {
  post: Post;
  /** The quotes page already names the target, so it passes false. */
  showEmbed?: boolean;
  /** Links the time to the post page. The post page itself passes false. */
  link?: boolean;
  /** The post page passes these so its owner menu can edit and leave. */
  onEdit?: () => void;
  onRemoved?: () => void;
  children?: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const when = relativeTime(i18n.language, post.created_at);
  const { data: me } = useMyInfoQuery();
  // Quote another user's post unless its owner blocked the viewer (PST-UI-010).
  const blockedReason = post.blocked_by_owner
    ? t("follows.blockedByThem")
    : undefined;
  const quoteReason =
    me?.handle === post.owner.handle ? t("posts.quote.own") : undefined;
  // Replies need the author's consent and no block against the viewer.
  const replyReason = post.blocked_by_owner
    ? t("follows.blockedByThem")
    : post.allow_replies
      ? undefined
      : t("posts.repliesClosed");
  return (
    <Card size="small">
      <Flex gap="middle" align="start">
        <ProfileAvatar
          size={40}
          displayName={post.owner.display_name}
          src={post.owner.picture_url}
          alt={t("posts.pictureAlt", { name: post.owner.display_name })}
        />
        <Flex vertical gap="small" style={{ flex: 1, minWidth: 0 }}>
          {post.repeated_by ? (
            <Small>
              {me?.handle === post.repeated_by.handle ? (
                t("posts.repeatedByYou")
              ) : (
                <Link to={`/u/${post.repeated_by.handle}`}>
                  {t("posts.repeatedBy", { handle: post.repeated_by.handle })}
                </Link>
              )}
            </Small>
          ) : null}
          <Flex justify="space-between" align="start" gap="small">
            <DotList>
              <Link to={`/u/${post.owner.handle}`}>
                <Typography.Text strong>
                  {post.owner.display_name}
                </Typography.Text>
              </Link>
              <Small>
                {link ? (
                  <Link to={postPath(post)}>
                    <time dateTime={post.created_at}>{when}</time>
                  </Link>
                ) : (
                  <time dateTime={post.created_at}>{when}</time>
                )}
              </Small>
              {post.edited ? <Tag>{t("posts.edited")}</Tag> : null}
            </DotList>
            {me?.handle === post.owner.handle ? (
              <PostOwnerMenu
                post={post}
                onEdit={onEdit}
                onRemoved={onRemoved}
              />
            ) : null}
          </Flex>
          <Typography.Paragraph
            style={{
              marginBottom: 0,
              whiteSpace: "pre-wrap",
              overflowWrap: "anywhere",
            }}
          >
            {post.body}
          </Typography.Paragraph>
          <PostTags tags={post.tags} />
          {showEmbed && post.kind === "quote" ? (
            <PostEmbed embed={post.embed} />
          ) : null}
          <Flex gap="large" align="center" wrap style={{ rowGap: 4 }}>
            <ActionSlot
              count={post.reply_count}
              label={t("posts.replyCount", { count: post.reply_count })}
              to={link ? postPath(post) : undefined}
            >
              <ReplyButton post={post} disabledReason={replyReason} />
            </ActionSlot>
            <ActionSlot
              count={post.quote_count}
              label={t("posts.quoteCount", { count: post.quote_count })}
              to={`${postPath(post)}/quotes`}
            >
              <ReshareMenu
                post={post}
                quoteReason={quoteReason}
                blockedReason={blockedReason}
              />
            </ActionSlot>
            {post.repeat_count > 0 ? (
              <Small>
                <Typography.Text
                  type="secondary"
                  style={{ whiteSpace: "nowrap" }}
                >
                  {t("posts.repeatCount", { count: post.repeat_count })}
                </Typography.Text>
              </Small>
            ) : null}
          </Flex>
          {link ? <LatestReplies post={post} /> : null}
          {children}
        </Flex>
      </Flex>
    </Card>
  );
}
