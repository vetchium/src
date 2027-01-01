import { Alert, App, Descriptions, Flex, Modal, Typography } from "antd";
import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { holds, ManageUsers } from "typespec/orgs/authorization/types";
import {
  type BillingInterval,
  entitlements,
  FreeTier,
  isOrgPlan,
  maxUsers,
  type OrgPlan,
} from "typespec/orgs/subscriptions/plans";
import type { OrgSubscription } from "typespec/orgs/subscriptions/subscriptions";
import { paths } from "../../app/paths";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { useMyInfoQuery } from "../account/queries";
import { planLabel } from "./labels";
import { planFeatures, usePlanFeature } from "./planFeatures";
import { useSetSubscriptionPlan } from "./queries";

export interface PlanChange {
  plan: OrgPlan;
  interval: BillingInterval;
  /** The label of the button that asked for it, repeated in the dialog. */
  action: string;
}

/** Confirms a plan change with everything it changes for the Org. */
export function ChangePlanDialog({
  subscription,
  change,
  locale,
  onClose,
}: {
  subscription: OrgSubscription;
  change: PlanChange | undefined;
  locale: string;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const { data: me } = useMyInfoQuery();
  const feature = usePlanFeature(locale);
  const mutation = useSetSubscriptionPlan();
  const { reset } = mutation;
  useEffect(() => {
    if (change !== undefined) reset();
  }, [change, reset]);

  const held = subscription.plan_oid;
  const limit = change === undefined ? 0 : maxUsers(change.plan);
  const excess = change !== undefined && subscription.seats_in_use > limit;
  const effects =
    change === undefined || !isOrgPlan(held)
      ? []
      : planFeatures.flatMap((key) => {
          const before = feature(held, key).text;
          const after = feature(change.plan, key).text;
          return before === after
            ? []
            : [
                {
                  key,
                  label: t(`plans.comparison.${key}`),
                  children: `${before} → ${after}`,
                },
              ];
        });
  const target =
    change === undefined
      ? ""
      : change.plan === FreeTier
        ? planLabel(t, change.plan)
        : `${planLabel(t, change.plan)} (${t(`plans.interval.${change.interval}`)})`;

  return (
    <Modal
      open={change !== undefined}
      title={t("plans.confirmTitle", { plan: target })}
      okText={change?.action}
      cancelText={t("plans.confirmBack")}
      confirmLoading={mutation.isPending}
      okButtonProps={{ disabled: excess }}
      onCancel={() => {
        if (!mutation.isPending) onClose();
      }}
      onOk={() => {
        if (change === undefined || excess) return;
        mutation.mutate(
          {
            plan_oid: change.plan,
            ...(change.plan === FreeTier
              ? {}
              : { billing_interval: change.interval }),
          },
          {
            onSuccess: () => {
              void message.success(t("plans.changed"));
              onClose();
            },
          },
        );
      }}
    >
      <Flex orientation="vertical" gap="middle">
        <Typography.Text>{t("plans.immediate")}</Typography.Text>
        {effects.length === 0 ? null : (
          <Descriptions column={1} size="small" items={effects} />
        )}
        {change !== undefined &&
        me?.logo_url !== undefined &&
        !entitlements[change.plan].allowsLogo ? (
          <Alert type="warning" title={t("plans.losesLogo")} />
        ) : null}
        {excess ? (
          <Alert
            type="error"
            title={t("plans.excessSeats", {
              used: subscription.seats_in_use,
              limit,
            })}
            action={
              me !== undefined && holds(me.permissions, ManageUsers) ? (
                <Link to={paths.members}>{t("navigation.members")}</Link>
              ) : undefined
            }
          />
        ) : null}
        <APIErrorAlert error={mutation.error} />
      </Flex>
    </Modal>
  );
}
