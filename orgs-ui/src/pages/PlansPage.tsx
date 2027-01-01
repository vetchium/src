import { Button, Flex, Skeleton, Space, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { OrgSuspended } from "typespec/orgs/account/account";
import { usePreferences } from "../app/preferences";
import { orgRegionSettings } from "../app/regions";
import { useAuth } from "../auth/AuthContext";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { useMyInfoQuery } from "../features/account/queries";
import { PlanComparison } from "../features/subscriptions/PlanComparison";
import { useMySubscriptionQuery } from "../features/subscriptions/queries";

export function PlansPage() {
  const { t } = useTranslation();
  const { language } = usePreferences();
  const subscription = useMySubscriptionQuery();
  const { data: me } = useMyInfoQuery();
  // The plans are those the session's own region offers.
  const tenantID = useAuth().session?.tenantId;
  if (tenantID === undefined || me === undefined) return null;

  return (
    <Flex orientation="vertical" gap="middle">
      <title>{t("plans.documentTitle")}</title>
      <div>
        <Typography.Title level={1}>{t("plans.title")}</Typography.Title>
        <Typography.Text type="secondary">
          {t("plans.description")}
        </Typography.Text>
      </div>
      {subscription.isPending ? (
        <div role="status" aria-label={t("plans.loadingLabel")}>
          <Skeleton active />
        </div>
      ) : subscription.isError ? (
        <Space orientation="vertical">
          <APIErrorAlert error={subscription.error} />
          <Button onClick={() => void subscription.refetch()}>
            {t("common.retry")}
          </Button>
        </Space>
      ) : (
        <PlanComparison
          subscription={subscription.data}
          tenantID={tenantID}
          configuredPlans={orgRegionSettings(tenantID).orgPlans}
          locale={language}
          changesLocked={me.org.org_state === OrgSuspended}
        />
      )}
    </Flex>
  );
}
