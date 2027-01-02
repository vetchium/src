import { useDateTimeFormat } from "@vetchium/portal-ui/date-time";
import { Card, Flex, Tag, Typography, theme } from "antd";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Post } from "typespec/hub/posts/posts";
import { DotList } from "../../components/common/DotList";
import { ProfileAvatar } from "../../components/common/ProfileAvatar";
import { ArticleCardBody } from "../articles/ArticleCardBody";
import { ModerationLabel } from "../moderation/ModerationLabel";
import { ReportMenu } from "../moderation/ReportMenu";
import { postReportTarget } from "../moderation/targets";
import { useMyInfoQuery } from "../profile/queries";
import { formatCount } from "./count";
import { LatestReplies } from "./LatestReplies";
import { useDisplayName } from "./names";
import { OpenPostInNewTab } from "./OpenPostInNewTab";
import { PostEmbed } from "./PostEmbed";
import { PostOwnerMenu } from "./PostOwnerMenu";
import { postReplyFieldID } from "./PostReplyComposer";
import { PostTags } from "./PostTags";
import { QuietLink } from "./QuietLink";
import { ReplyButton } from "./ReplyButton";
import { ReshareMenu } from "./ReshareMenu";
import {
  countRepeat,
  type PendingRepeatCount,
  shownRepeatCount,
} from "./repeatCount";
import { relativeTime } from "./time";

/** Timestamps and counts, one step below the body text by the theme token. */
function Small({ children }: { children: ReactNode }) {
  const { token } = theme.useToken();
  return (
    <Typography.Text type="secondary" style={{ fontSize: token.fontSizeSM }}>
      {children}
    </Typography.Text>
  );
}

/**
 * One fixed-width slot per action, so Reply is always first and the re-share menu second
 * whatever a viewer may do. The count shows only above zero and is not a
 * control: the post page lists what it counts (PST-UI-021).
 */
function ActionSlot({
  count,
  label,
  children,
}: {
  count: number;
  label: string;
  children: ReactNode;
}) {
  const { i18n } = useTranslation();
  return (
    <Flex align="center" style={{ width: 72 }}>
      <Flex style={{ width: 24 }}>{children}</Flex>
      {count > 0 ? (
        <Small>
          <Typography.Text
            type="secondary"
            aria-label={label}
            style={{ whiteSpace: "nowrap" }}
          >
            {formatCount(count, i18n.language)}
          </Typography.Text>
        </Small>
      ) : null}
    </Flex>
  );
}

export function postPath(post: Post): string {
  return `/u/${post.owner.handle}/posts/${post.post_id}`;
}

/** One post: owner, time, plain-text words or an Article's card, and the counts
 * (PST-POS-009, ART-UI-001). */
export function PostCard({
  post,
  link = true,
  showEmbed = true,
  onEdit,
  onRemoved,
  fullArticle,
  children,
}: {
  post: Post;
  /** The Article page passes the whole text in place of the card's excerpt,
   * and the card then shows the date of the first publish. */
  fullArticle?: ReactNode;
  /** The quotes list sits under its target, so it passes false. */
  showEmbed?: boolean;
  /** Shows the new-tab link to the post page. The post page passes false. */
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
  // Kept only while this card is on screen; the next one reads the server.
  const [pendingRepeat, setPendingRepeat] = useState<PendingRepeatCount>();
  // The re-share button does both, so its one number counts both.
  const reshareCount =
    shownRepeatCount(post.repeat_count, pendingRepeat) + post.quote_count;
  // The author keeps replying with replies off (PST-UI-009, PST-RPL-003).
  const replyReason = post.blocked_by_owner
    ? t("follows.blockedByThem")
    : post.allow_replies || me?.handle === post.owner.handle
      ? undefined
      : t("posts.repliesClosed");
  // On a card the icon opens the reply box; the post page has the composer.
  const [focusToken, setFocusToken] = useState(0);
  const repeater = useDisplayName(post.repeated_by?.handle ?? "");
  const { date } = useDateTimeFormat();
  const reportTarget = postReportTarget(post, me?.handle);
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
                <QuietLink to={`/u/${post.repeated_by.handle}`}>
                  {t("posts.repeatedBy", { name: repeater })}
                </QuietLink>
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
                <time dateTime={post.created_at}>
                  {fullArticle ? date(post.created_at, "long") : when}
                </time>
                {link ? (
                  <>
                    {" "}
                    <OpenPostInNewTab path={postPath(post)} />
                  </>
                ) : null}
              </Small>
              {post.kind === "article" && !fullArticle ? (
                <Tag>{t("articles.tag")}</Tag>
              ) : null}
              {post.edited && post.kind !== "article" ? (
                <Tag>{t("posts.edited")}</Tag>
              ) : null}
            </DotList>
            {me?.handle === post.owner.handle ? (
              <PostOwnerMenu
                post={post}
                onEdit={onEdit}
                onRemoved={onRemoved}
              />
            ) : reportTarget ? (
              <ReportMenu target={reportTarget} label={t("posts.menu.label")} />
            ) : null}
          </Flex>
          {post.moderation ? (
            <ModerationLabel
              reasonCode={post.moderation.reason_code}
              authorText={post.moderation.author_text}
            />
          ) : null}
          {fullArticle ??
            (post.article ? (
              <ArticleCardBody
                article={post.article}
                path={postPath(post)}
                postID={post.post_id}
              />
            ) : (
              <Typography.Paragraph
                style={{
                  marginBottom: 0,
                  whiteSpace: "pre-wrap",
                  overflowWrap: "anywhere",
                }}
              >
                {post.body}
              </Typography.Paragraph>
            ))}
          <PostTags tags={post.tags} />
          {showEmbed && post.kind === "quote" ? (
            <PostEmbed embed={post.embed} />
          ) : null}
          {/* A hidden post takes no reply and no re-share (MOD-PST-007). */}
          {post.moderation ? null : (
            <Flex gap="large" align="center" wrap style={{ rowGap: 4 }}>
              <ActionSlot
                count={post.reply_count}
                label={t("posts.replyCount", { count: post.reply_count })}
              >
                <ReplyButton
                  disabledReason={replyReason}
                  onReply={() =>
                    link
                      ? setFocusToken((token) => token + 1)
                      : document.getElementById(postReplyFieldID)?.focus()
                  }
                />
              </ActionSlot>
              <ActionSlot
                count={reshareCount}
                label={t("posts.reshareCount", { count: reshareCount })}
              >
                <ReshareMenu
                  post={post}
                  quoteReason={quoteReason}
                  blockedReason={blockedReason}
                  onRepeatCounted={(change) =>
                    setPendingRepeat((pending) =>
                      countRepeat(post.repeat_count, pending, change),
                    )
                  }
                />
              </ActionSlot>
            </Flex>
          )}
          {link ? <LatestReplies post={post} focusToken={focusToken} /> : null}
          {children}
        </Flex>
      </Flex>
    </Card>
  );
}
