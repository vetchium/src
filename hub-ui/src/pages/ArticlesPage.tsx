import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useDateTimeFormat } from "@vetchium/portal-ui/date-time";
import {
  Alert,
  App,
  Button,
  Card,
  Empty,
  Flex,
  Skeleton,
  Tabs,
  Tag,
  Typography,
} from "antd";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useSearchParams } from "react-router";
import {
  type ArticleState,
  articleStates,
  isArticleState,
  type MyArticleSummary,
} from "typespec/hub/articles/articles";
import { planIncludes, SilverTier } from "typespec/hub/subscriptions/plans";
import { useActionKey } from "../api/actionKey";
import { hubAPI } from "../api/hub";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { articleEditPath, articlePath } from "../features/articles/paths";
import {
  myArticlesQueryKey,
  refreshArticleReaders,
  useArticleCountsQuery,
  useMyArticlesQuery,
  useUnpublishArticleMutation,
} from "../features/articles/queries";
import { ModerationLabel } from "../features/moderation/ModerationLabel";
import { useMyInfoQuery } from "../features/profile/queries";
import { useMySubscriptionQuery } from "../features/subscriptions/queries";

// The share of the Article limit from which the page warns.
const warnFrom = 0.8;

/** The author's own Articles by state (ART-UI-011). Below Silver it offers the
 * upgrade and keeps View, Unpublish, and Delete. */
export function ArticlesPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [search, setSearch] = useSearchParams();
  const tab = search.get("tab");
  const state: ArticleState = isArticleState(tab) ? tab : "draft";
  const subscription = useMySubscriptionQuery();
  const counts = useArticleCountsQuery();
  const articles = useMyArticlesQuery(state);
  const withKey = useActionKey();
  const entitled =
    subscription.data !== undefined &&
    planIncludes(subscription.data.plan_oid, SilverTier);
  const create = useMutation({
    mutationFn: () => withKey("create", (key) => hubAPI.createArticle({}, key)),
    onSuccess: (article) => navigate(articleEditPath(article.article_id)),
  });
  const total = counts.data
    ? counts.data.draft + counts.data.published + counts.data.unpublished
    : 0;
  const limit = counts.data?.limit;
  const full = limit !== undefined && total >= limit;
  const list = articles.data?.pages.flatMap((page) => page.articles) ?? [];
  const error =
    subscription.error ?? counts.error ?? articles.error ?? create.error;

  return (
    <Flex vertical gap="middle">
      <Flex wrap justify="space-between" align="start" gap="middle">
        <div>
          <Typography.Title level={1} style={{ marginTop: 0 }}>
            {t("articles.list.title")}
          </Typography.Title>
          <Typography.Text type="secondary">
            {t("articles.list.subtitle")}
          </Typography.Text>
        </div>
        {entitled ? (
          <Button
            type="primary"
            disabled={full}
            loading={create.isPending}
            onClick={() => create.mutate()}
          >
            {t("articles.list.new")}
          </Button>
        ) : null}
      </Flex>
      {subscription.data !== undefined && !entitled ? (
        <Alert
          type="info"
          showIcon
          title={t("articles.upgrade.title")}
          description={
            <Flex vertical align="start">
              {t("articles.upgrade.description")}
              <Link to="/plan">{t("articles.upgrade.link")}</Link>
            </Flex>
          }
        />
      ) : null}
      {limit !== undefined && total >= limit * warnFrom ? (
        <Alert
          type={full ? "error" : "warning"}
          showIcon
          title={t(
            full ? "articles.list.limitReached" : "articles.list.limitNear",
            { count: total, limit },
          )}
        />
      ) : null}
      {error ? <APIErrorAlert error={error} /> : null}
      <Tabs
        activeKey={state}
        onChange={(key) => setSearch(key === "draft" ? {} : { tab: key })}
        items={articleStates.map((key) => ({
          key,
          label: counts.data
            ? t("articles.list.tab", {
                state: t(`articles.state.${key}`),
                count: counts.data[key],
              })
            : t(`articles.state.${key}`),
        }))}
      />
      {articles.isPending ? <Skeleton active /> : null}
      {articles.isSuccess && list.length === 0 ? (
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description={t(`articles.list.empty.${state}`)}
        >
          {entitled && state === "draft" ? (
            <Button
              disabled={full}
              loading={create.isPending}
              onClick={() => create.mutate()}
            >
              {t("articles.list.new")}
            </Button>
          ) : null}
        </Empty>
      ) : null}
      {list.map((article) => (
        <ArticleRow
          key={article.article_id}
          article={article}
          entitled={entitled}
        />
      ))}
      {articles.hasNextPage ? (
        <Flex justify="center">
          <Button
            loading={articles.isFetchingNextPage}
            onClick={() => void articles.fetchNextPage()}
          >
            {t("articles.list.more")}
          </Button>
        </Flex>
      ) : null}
    </Flex>
  );
}

function ArticleRow({
  article,
  entitled,
}: {
  article: MyArticleSummary;
  entitled: boolean;
}) {
  const { t } = useTranslation();
  const { message, modal } = App.useApp();
  const format = useDateTimeFormat();
  const queryClient = useQueryClient();
  const me = useMyInfoQuery();
  const unpublish = useUnpublishArticleMutation();
  const remove = useMutation({
    mutationFn: () => hubAPI.deleteArticle({ article_id: article.article_id }),
  });
  const title = article.title || t("articles.untitled");
  const published = article.state === "published";
  // A hidden Article takes no write but its removal (MOD-PST-007).
  const hidden = article.moderation !== undefined;
  const changed = () =>
    queryClient.invalidateQueries({ queryKey: myArticlesQueryKey });

  return (
    <Card size="small">
      <Flex vertical gap="small">
        <Typography.Title
          level={2}
          style={{ margin: 0, fontSize: "1.1em", overflowWrap: "anywhere" }}
        >
          <Link to={articleEditPath(article.article_id)}>{title}</Link>
        </Typography.Title>
        <Flex wrap gap="small" align="center">
          <Tag color={published ? "success" : "default"}>
            {t(`articles.state.${article.state}`)}
          </Tag>
          <Typography.Text type="secondary">
            {t("articles.list.changed", {
              time: format.dateTime(article.updated_at),
            })}
          </Typography.Text>
        </Flex>
        {article.moderation ? (
          <ModerationLabel
            reasonCode={article.moderation.reason_code}
            authorText={article.moderation.author_text}
          />
        ) : null}
        <Flex wrap gap="middle" align="center">
          {entitled && !hidden ? (
            <Link
              to={articleEditPath(article.article_id)}
              aria-label={t("articles.list.editNamed", { title })}
            >
              {t("articles.list.edit")}
            </Link>
          ) : null}
          {published && article.slug && me.data ? (
            <Link
              to={articlePath(me.data.handle, article.slug)}
              aria-label={t("articles.list.viewNamed", { title })}
            >
              {t("articles.list.view")}
            </Link>
          ) : null}
          {!entitled && published && !hidden ? (
            <Button
              size="small"
              onClick={() =>
                modal.confirm({
                  title: t("articles.unpublishTitle"),
                  content: t("articles.unpublishContent"),
                  okText: t("articles.unpublish"),
                  cancelText: t("common.cancel"),
                  onOk: async () => {
                    await unpublish.mutateAsync(article.article_id);
                    await changed();
                    void message.success(t("articles.unpublishDone"));
                  },
                })
              }
            >
              {t("articles.unpublish")}
            </Button>
          ) : null}
          {entitled && !hidden ? null : (
            <Button
              size="small"
              danger
              onClick={() =>
                modal.confirm({
                  title: t("articles.editor.deleteTitle"),
                  content: t("articles.editor.deleteContent"),
                  okText: t("articles.editor.delete"),
                  okButtonProps: { danger: true },
                  cancelText: t("common.cancel"),
                  onOk: async () => {
                    await remove.mutateAsync();
                    await refreshArticleReaders(queryClient);
                    await changed();
                    void message.success(t("articles.editor.deleted"));
                  },
                })
              }
            >
              {t("articles.editor.delete")}
            </Button>
          )}
        </Flex>
        {unpublish.error || remove.error ? (
          <APIErrorAlert error={unpublish.error ?? remove.error} />
        ) : null}
      </Flex>
    </Card>
  );
}
