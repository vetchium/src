import { Alert, Space } from "antd";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { planIncludes, SilverTier } from "typespec/hub/subscriptions/plans";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { useMySubscriptionQuery } from "../subscriptions/queries";
import { PostComposer } from "./PostComposer";

/** The composer on Silver and above, else the upgrade prompt (PST-UI-004). */
export function OwnerComposer() {
  const { t } = useTranslation();
  const subscription = useMySubscriptionQuery();
  if (subscription.isPending) return null;
  if (subscription.isError) return <APIErrorAlert error={subscription.error} />;
  if (planIncludes(subscription.data.plan_oid, SilverTier)) {
    return <PostComposer />;
  }
  return (
    <Alert
      type="info"
      showIcon
      title={t("posts.upgrade.title")}
      description={
        <Space orientation="vertical">
          {t("posts.upgrade.description")}
          <Link to="/plan">{t("posts.upgrade.link")}</Link>
        </Space>
      }
    />
  );
}
