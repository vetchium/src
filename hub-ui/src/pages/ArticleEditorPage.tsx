import { getProblemType } from "@vetchium/portal-ui/api";
import { Button, Result, Skeleton } from "antd";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { planIncludes, SilverTier } from "typespec/hub/subscriptions/plans";
import { HubArticleNotFoundError } from "typespec/problem/hub/articles";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { ArticleEditor } from "../features/articles/ArticleEditor";
import { useMyArticleQuery } from "../features/articles/queries";
import { useMyInfoQuery } from "../features/profile/queries";
import { useMySubscriptionQuery } from "../features/subscriptions/queries";

export function ArticleEditorPage() {
  const { t } = useTranslation();
  const { articleId = "" } = useParams();
  const article = useMyArticleQuery(articleId);
  const me = useMyInfoQuery();
  const subscription = useMySubscriptionQuery();

  if (getProblemType(article.error) === HubArticleNotFoundError.type) {
    return (
      <Result
        status="404"
        title={t("articles.notFoundTitle")}
        extra={
          <Link to="/articles">
            <Button type="primary">{t("articles.editor.backToList")}</Button>
          </Link>
        }
      />
    );
  }
  const error = article.error ?? me.error ?? subscription.error;
  if (error) return <APIErrorAlert error={error} />;
  if (!article.data || !me.data || !subscription.data) {
    return <Skeleton active />;
  }
  const title = article.data.title || t("articles.untitled");
  return (
    <>
      <title>{t("articles.documentTitle", { title })}</title>
      <ArticleEditor
        key={articleId}
        article={article.data}
        handle={me.data.handle}
        entitled={planIncludes(subscription.data.plan_oid, SilverTier)}
      />
    </>
  );
}
