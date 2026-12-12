import { Button, Flex, Tag, Typography, theme } from "antd";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Post } from "typespec/hub/posts/posts";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { ProfileAvatar } from "../../components/common/ProfileAvatar";
import { QuietLink } from "./QuietLink";
import { useLatestRepliesQuery, useProfileCards } from "./queries";
import { relativeTime } from "./time";

/** The newest replies of a post under its card, newest first (PST-THR-012). */
export function LatestReplies({ post }: { post: Post }) {
  const { t, i18n } = useTranslation();
  const { token } = theme.useToken();
  const query = useLatestRepliesQuery(
    post.owner.handle,
    post.post_id,
    post.reply_count > 0,
  );
  const replies = (
    query.data?.pages.flatMap((page) => page.replies) ?? []
  ).filter((reply) => reply.state !== "placeholder");
  const cards = useProfileCards(replies.map((reply) => reply.author_handle));
  if (post.reply_count === 0) return null;
  return (
    <Flex
      vertical
      gap="small"
      style={{
        paddingInlineStart: token.padding,
        borderInlineStart: `2px solid ${token.colorBorderSecondary}`,
      }}
    >
      {query.isError ? <APIErrorAlert error={query.error} /> : null}
      {replies.map((reply) => {
        const card = cards.data?.get(reply.author_handle);
        const name = card?.display_name ?? reply.author_handle;
        return (
          <Flex key={reply.reply_id} gap="small" align="start">
            <ProfileAvatar
              size={24}
              displayName={name}
              src={card?.picture_url}
              alt={t("posts.pictureAlt", { name })}
            />
            <Flex vertical style={{ flex: 1, minWidth: 0 }}>
              <Flex gap="small" wrap align="center">
                <Link to={`/u/${reply.author_handle}`}>
                  <Typography.Text strong>{name}</Typography.Text>
                </Link>
                <Typography.Text style={{ fontSize: token.fontSizeSM }}>
                  <QuietLink
                    to={`/u/${post.owner.handle}/posts/${post.post_id}/replies/${reply.reply_id}`}
                  >
                    <time dateTime={reply.created_at}>
                      {relativeTime(i18n.language, reply.created_at)}
                    </time>
                  </QuietLink>
                </Typography.Text>
                {reply.state === "hidden" ? (
                  <Tag>{t("posts.thread.hiddenLabel")}</Tag>
                ) : null}
              </Flex>
              <Typography.Paragraph
                style={{
                  marginBottom: 0,
                  whiteSpace: "pre-wrap",
                  overflowWrap: "anywhere",
                }}
              >
                {reply.body}
              </Typography.Paragraph>
            </Flex>
          </Flex>
        );
      })}
      {query.hasNextPage ? (
        <div>
          <Button
            type="link"
            size="small"
            style={{ paddingInline: 0 }}
            loading={query.isFetchingNextPage}
            onClick={() => void query.fetchNextPage()}
          >
            {t("posts.thread.more")}
          </Button>
        </div>
      ) : null}
    </Flex>
  );
}
