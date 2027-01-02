import { useImageRenewal } from "@vetchium/portal-ui/articles";
import { useDateTimeFormat } from "@vetchium/portal-ui/date-time";
import { Alert, Breadcrumb, Flex, Skeleton, Typography, theme } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";
import { type Article, isSlug } from "typespec/hub/articles/articles";
import { isPostID } from "typespec/hub/posts/posts";
import type { Reply } from "typespec/hub/posts/replies";
import { isProfileAddress } from "typespec/hub/profile/public";
import { HubPostNotFoundError } from "typespec/problem/hub/posts";
import { isProblem } from "../api/client";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { DotList } from "../components/common/DotList";
import { NoIndex } from "../components/common/NoIndex";
import { ArticleMarkdown } from "../features/articles/ArticleMarkdown";
import { articleEditPath } from "../features/articles/paths";
import { useArticleQuery } from "../features/articles/queries";
import { PostNames } from "../features/posts/names";
import { PostCard } from "../features/posts/PostCard";
import { PostReplyComposer } from "../features/posts/PostReplyComposer";
import { ReactionTabs } from "../features/posts/ReactionTabs";
import { replyContextOf } from "../features/posts/replyContext";
import { useMyInfoQuery } from "../features/profile/queries";

export function ArticlePage() {
  return (
    <>
      <NoIndex />
      <ArticleView />
    </>
  );
}

function NotFound() {
  const { t } = useTranslation();
  return (
    <Alert
      type="warning"
      showIcon
      title={t("articles.notFoundTitle")}
      description={t("articles.notFoundDescription")}
    />
  );
}

/** The title, the dates, and the whole text, inside the Article's post card. */
function FullArticle({
  article,
  onImageError,
}: {
  article: Article;
  onImageError: () => void;
}) {
  const { t } = useTranslation();
  const { date } = useDateTimeFormat();
  const { token } = theme.useToken();
  const { post, body, images } = article;
  const card = post.article;
  if (!card) return null;
  return (
    <Flex vertical gap="middle">
      <div>
        <Typography.Title
          level={1}
          style={{
            marginBottom: 0,
            fontSize: token.fontSizeHeading2,
            overflowWrap: "anywhere",
          }}
        >
          {card.title}
        </Typography.Title>
        <DotList>
          {/* The card's header holds the date of the first publish. */}
          {Date.parse(card.updated_at) > Date.parse(post.created_at) ? (
            <Typography.Text type="secondary">
              {t("articles.updated", { date: date(card.updated_at, "long") })}
            </Typography.Text>
          ) : null}
          <Typography.Text type="secondary">
            {t("articles.readingTime", { count: card.reading_minutes })}
          </Typography.Text>
        </DotList>
      </div>
      <ArticleMarkdown
        idPrefix={post.post_id}
        images={images}
        onImageError={onImageError}
        source={body}
      />
    </Flex>
  );
}

function ArticleView() {
  const { t } = useTranslation();
  const params = useParams();
  const address = (params.address ?? "").toLowerCase();
  const slug = params.slug ?? "";
  const replyID = params.replyId;
  const valid =
    isProfileAddress(address) &&
    isSlug(slug) &&
    (replyID === undefined || isPostID(replyID));
  const article = useArticleQuery(address, slug, valid);
  const { data: me } = useMyInfoQuery();
  const navigate = useNavigate();
  const [composed, setComposed] = useState<Reply[]>([]);
  const onImageError = useImageRenewal(() => {
    void article.refetch({ cancelRefetch: false });
  });
  if (!valid) return <NotFound />;
  if (isProblem(article.error, HubPostNotFoundError.type)) return <NotFound />;
  if (article.data === undefined) {
    return article.isError ? (
      <APIErrorAlert error={article.error} />
    ) : (
      <Skeleton active />
    );
  }
  // The address the reader used stays, alias or handle (ART-SLG-004).
  const { post } = article.data;
  const title = post.article?.title ?? "";
  return (
    <PostNames posts={[post]}>
      <Flex vertical gap="middle">
        <title>{t("articles.documentTitle", { title })}</title>
        <Breadcrumb
          items={[
            {
              title: <Link to="/timeline">{t("navigation.timeline")}</Link>,
            },
            { title: t("articles.tag") },
          ]}
        />
        <PostCard
          post={post}
          link={false}
          fullArticle={
            <FullArticle article={article.data} onImageError={onImageError} />
          }
          // A hidden Article offers Delete in place of Unpublish, which leaves
          // no editor to open.
          onRemoved={() =>
            void navigate(
              post.moderation ? "/articles" : articleEditPath(post.post_id),
            )
          }
        >
          <PostReplyComposer
            ctx={replyContextOf(post, me?.handle)}
            allowReplies={post.allow_replies}
            ownerName={post.owner.display_name}
            onPosted={(reply) => setComposed((now) => [...now, reply])}
          />
        </PostCard>
        <ReactionTabs
          post={post}
          viewer={me?.handle}
          focusID={replyID}
          posted={composed}
        />
      </Flex>
    </PostNames>
  );
}
