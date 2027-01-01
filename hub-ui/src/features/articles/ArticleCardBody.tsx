import { useQueryClient } from "@tanstack/react-query";
import { Flex, Typography, theme } from "antd";
import { useCallback, useId, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { ArticleCard } from "typespec/hub/posts/article_card";
import { DotList } from "../../components/common/DotList";
import { postsQueryKey } from "../posts/queries";
import { ArticleMarkdown } from "./ArticleMarkdown";

/**
 * The title, excerpt, and reading time of an Article inside a post card or an
 * embed (ART-UI-001). The links go by the post ID, which a slug change does not
 * break (ART-SLG-005).
 */
export function ArticleCardBody({
  postID,
  path,
  article,
  preview = false,
}: {
  postID: string;
  /** The address of the Article by its post ID. */
  path: string;
  article: ArticleCard;
  /** The quote dialog's preview, which no click may leave. */
  preview?: boolean;
}) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const queryClient = useQueryClient();
  // One Article can be on a page twice, as a Repeat or inside a quote.
  const instance = useId();
  // A signed image URL that stopped working is read again once (ART-IMG-007).
  const reread = useRef(false);
  const onImageError = useCallback(() => {
    if (reread.current) return;
    reread.current = true;
    void queryClient.invalidateQueries(
      { queryKey: postsQueryKey },
      { cancelRefetch: false },
    );
  }, [queryClient]);
  return (
    <Flex vertical gap="small">
      <Typography.Title
        level={2}
        style={{
          margin: 0,
          fontSize: token.fontSizeHeading4,
          overflowWrap: "anywhere",
        }}
      >
        {preview ? article.title : <Link to={path}>{article.title}</Link>}
      </Typography.Title>
      <div inert={preview}>
        <ArticleMarkdown
          idPrefix={`${postID}${instance}`}
          images={article.images}
          onImageError={onImageError}
          source={article.excerpt}
        />
      </div>
      <DotList>
        {article.excerpt_truncated && !preview ? (
          <Link
            aria-label={`${t("articles.readMore")}: ${article.title}`}
            to={path}
          >
            {t("articles.readMore")}
          </Link>
        ) : null}
        <Typography.Text type="secondary">
          {t("articles.readingTime", { count: article.reading_minutes })}
        </Typography.Text>
      </DotList>
    </Flex>
  );
}
