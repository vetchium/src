import { Card, Flex, Typography, theme } from "antd";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import type { EmbeddedPost } from "typespec/hub/posts/posts";
import type {
  PostEmbed as PostEmbedData,
  QuoteTarget,
} from "typespec/hub/posts/quotes";
import { ProfileAvatar } from "../../components/common/ProfileAvatar";
import { OpeningCard } from "../openings/OpeningCard";
import { QuietLink } from "./QuietLink";
import { relativeTime } from "./time";

function targetPath(target: QuoteTarget): string {
  return target.type === "timeline_post"
    ? `/u/${target.owner}/posts/${target.post_id}`
    : `/org/${encodeURIComponent(target.org_domain)}/openings/${target.opening_number}`;
}

/** A post inside an embed, as X shows a quoted post: a small header of
 * avatar, name, and time, then the words, with no embed of its own. */
export function EmbeddedPostBody({
  post,
  preview = false,
}: {
  post: EmbeddedPost;
  preview?: boolean;
}) {
  const { t, i18n } = useTranslation();
  const { token } = theme.useToken();
  const path = `/u/${post.owner.handle}/posts/${post.post_id}`;
  const time = (
    <time dateTime={post.created_at}>
      {relativeTime(i18n.language, post.created_at)}
    </time>
  );
  return (
    <Flex vertical gap="small">
      <Flex gap="small" align="center" wrap>
        <ProfileAvatar
          size={20}
          displayName={post.owner.display_name}
          src={post.owner.picture_url}
          alt={t("posts.pictureAlt", { name: post.owner.display_name })}
        />
        <Link to={path}>
          <Typography.Text strong>{post.owner.display_name}</Typography.Text>
        </Link>
        <Typography.Text
          type="secondary"
          style={{ fontSize: token.fontSizeSM }}
        >
          {preview ? time : <QuietLink to={path}>{time}</QuietLink>}
        </Typography.Text>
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
      {post.quote_target ? (
        // One level only: a quote inside an embed is a link (PST-QTE-010).
        <Link to={targetPath(post.quote_target)}>
          {t("posts.embed.nested")}
        </Link>
      ) : null}
    </Flex>
  );
}

/**
 * The target of a quote post as read at response time. The embed is
 * `unavailable` when the target is gone, detached, or not yet recorded by the
 * owner's tenant (PST-QTE-009, PST-QTE-011). A click anywhere on a quoted post
 * opens it, except in the quote dialog's preview, which would lose the draft.
 */
export function PostEmbed({
  embed,
  preview = false,
}: {
  embed: PostEmbedData | undefined;
  preview?: boolean;
}) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const navigate = useNavigate();
  const original = !preview && embed?.state === "post" ? embed.post : undefined;
  if (embed?.state === "opening") {
    return (
      <OpeningCard
        opening={embed.opening.opening}
        domain={embed.opening.org.domain}
        org={embed.opening.org}
      />
    );
  }
  return (
    <Card
      size="small"
      hoverable={original !== undefined}
      onClick={(event) => {
        // Links inside keep their own target, and selecting words is not a click.
        if (original === undefined) return;
        if ((event.target as Element).closest("a") !== null) return;
        if (window.getSelection()?.toString()) return;
        void navigate(`/u/${original.owner.handle}/posts/${original.post_id}`);
      }}
      role="group"
      aria-label={t("posts.embed.label")}
      styles={{ root: { borderRadius: token.borderRadiusLG } }}
    >
      {embed?.state === "post" ? (
        <EmbeddedPostBody post={embed.post} preview={preview} />
      ) : (
        <Typography.Text type="secondary">
          {t("posts.embed.unavailable")}
        </Typography.Text>
      )}
    </Card>
  );
}
