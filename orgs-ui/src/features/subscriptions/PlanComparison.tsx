import {
  Alert,
  Button,
  Card,
  Descriptions,
  Flex,
  Grid,
  Segmented,
  Table,
  Tag,
  Typography,
  theme,
} from "antd";
import type { ReactNode } from "react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  type BillingInterval,
  FreeTier,
  isOrgPlan,
  type OrgPlan,
  planRank,
} from "typespec/orgs/subscriptions/plans";
import type { OrgSubscription } from "typespec/orgs/subscriptions/subscriptions";
import { ChangePlanDialog, type PlanChange } from "./ChangePlanDialog";
import { formatPrice } from "./format";
import { planLabel } from "./labels";
import { presentablePlans } from "./offeredPlans";
import { type PlanFeature, planFeatures, usePlanFeature } from "./planFeatures";
import { planPrice } from "./prices";
import { seatUse } from "./seatUse";

/** The offered plans side by side, each with its price and the action that
 * moves the Org to it. Below `md` the columns become one card per plan. */
export function PlanComparison({
  subscription,
  tenantID,
  configuredPlans,
  locale,
  changesLocked,
}: {
  subscription: OrgSubscription;
  tenantID: string;
  configuredPlans: readonly OrgPlan[];
  locale: string;
  changesLocked: boolean;
}) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const stacked = Grid.useBreakpoint().md === false;
  const feature = usePlanFeature(locale);
  const [interval, setInterval] = useState<BillingInterval>(
    subscription.billing_interval ?? "month",
  );
  const [change, setChange] = useState<PlanChange>();
  const held = subscription.plan_oid;
  const known = isOrgPlan(held);
  const options = presentablePlans(tenantID, configuredPlans);
  const seats = seatUse(subscription);

  const action = (plan: OrgPlan): string | undefined => {
    if (!known || changesLocked) return undefined;
    if (plan === held) {
      return plan === FreeTier || interval === subscription.billing_interval
        ? undefined
        : t(`plans.actions.interval.${interval}`);
    }
    if (plan === FreeTier) return t("plans.actions.switchToFree");
    return planRank(plan) > planRank(held)
      ? t("plans.actions.upgrade")
      : t("plans.actions.downgrade");
  };

  const planName = (plan: OrgPlan) => (
    <Flex align="center" gap="small" wrap>
      {planLabel(t, plan)}
      {plan === held ? <Tag color="blue">{t("plans.currentBadge")}</Tag> : null}
    </Flex>
  );

  const offer = (plan: OrgPlan) => {
    const price = planPrice(tenantID, plan, interval);
    const label = action(plan);
    return (
      <Flex
        orientation="vertical"
        gap="small"
        align="start"
        data-testid={`plan-${plan}`}
      >
        <Flex align="baseline" gap="small" wrap>
          <Typography.Text strong style={{ fontSize: token.fontSizeHeading4 }}>
            {price === undefined
              ? t("plans.names.org-free-tier")
              : formatPrice(price.amount, price.currency, locale)}
          </Typography.Text>
          {plan === FreeTier ? null : (
            <Typography.Text type="secondary">
              {t(`plans.pricePeriod.${interval}`)}
            </Typography.Text>
          )}
        </Flex>
        {label === undefined ? null : (
          <Button
            type={planRank(plan) > planRank(held) ? "primary" : "default"}
            onClick={() => setChange({ plan, interval, action: label })}
          >
            {label}
          </Button>
        )}
      </Flex>
    );
  };

  const value = (plan: OrgPlan, key: PlanFeature) => {
    const { text, included } = feature(plan, key);
    return (
      <Typography.Text type={included ? undefined : "secondary"}>
        {text}
      </Typography.Text>
    );
  };

  const rows: {
    key: string;
    label: string;
    cell: (plan: OrgPlan) => ReactNode;
  }[] = [
    { key: "price", label: t("plans.comparison.price"), cell: offer },
    ...planFeatures.map((key) => ({
      key,
      label: t(`plans.comparison.${key}`),
      cell: (plan: OrgPlan) => value(plan, key),
    })),
  ];
  // Prices line up at the top, whether or not a button is below them.
  const column = (plan?: OrgPlan) => ({
    style: {
      verticalAlign: "top",
      ...(plan === held ? { background: token.colorPrimaryBg } : {}),
    },
  });

  return (
    <Flex orientation="vertical" gap="large">
      {known ? null : (
        <Alert
          type="warning"
          showIcon
          title={t("plans.unknownPlanTitle")}
          description={t("plans.unknownPlanDescription", { plan: held })}
        />
      )}
      {changesLocked ? (
        <Alert type="warning" showIcon title={t("plans.lockedSuspended")} />
      ) : null}
      <Flex align="center" justify="space-between" gap="middle" wrap>
        <Flex gap="small" wrap data-testid="current-subscription">
          <Typography.Text>{t("plans.current.label")}</Typography.Text>
          <Typography.Text strong data-testid="current-plan">
            {planLabel(t, held)}
            {subscription.billing_interval === undefined
              ? null
              : ` · ${t(`plans.interval.${subscription.billing_interval}`)}`}
          </Typography.Text>
          <Typography.Text
            type={
              seats === "full"
                ? "danger"
                : seats === "low"
                  ? "warning"
                  : "secondary"
            }
          >
            {t("plans.current.seats", {
              used: subscription.seats_in_use,
              limit: subscription.seat_limit,
            })}
          </Typography.Text>
        </Flex>
        <Flex align="center" gap="small" wrap>
          <Segmented<BillingInterval>
            aria-label={t("plans.billingIntervalLabel")}
            value={interval}
            options={[
              { label: t("plans.interval.month"), value: "month" },
              { label: t("plans.interval.year"), value: "year" },
            ]}
            onChange={setInterval}
          />
          <Tag color="green">{t("plans.annualSaving")}</Tag>
        </Flex>
      </Flex>
      {stacked ? (
        options.map((plan) => (
          <Card
            key={plan}
            title={
              <Typography.Title
                level={2}
                style={{ margin: 0, fontSize: token.fontSizeHeading4 }}
              >
                {planName(plan)}
              </Typography.Title>
            }
          >
            <Flex orientation="vertical" gap="middle">
              {offer(plan)}
              <Descriptions
                column={1}
                size="small"
                items={planFeatures.map((key) => ({
                  key,
                  label: t(`plans.comparison.${key}`),
                  children: value(plan, key),
                }))}
              />
            </Flex>
          </Card>
        ))
      ) : (
        <Table
          pagination={false}
          size="middle"
          tableLayout="fixed"
          rowKey="key"
          dataSource={rows}
          columns={[
            {
              title: t("plans.comparison.feature"),
              dataIndex: "label",
              key: "feature",
              rowScope: "row",
              onCell: () => column(),
            },
            ...options.map((plan) => ({
              title: planName(plan),
              key: plan,
              onHeaderCell: () => column(plan),
              onCell: () => column(plan),
              render: (_: unknown, row: (typeof rows)[number]) =>
                row.cell(plan),
            })),
          ]}
        />
      )}
      <Typography.Text type="secondary">
        {t("plans.pricingNote")} {t("plans.development")} {t("plans.fossNote")}
      </Typography.Text>
      <ChangePlanDialog
        subscription={subscription}
        change={change}
        locale={locale}
        onClose={() => setChange(undefined)}
      />
    </Flex>
  );
}
