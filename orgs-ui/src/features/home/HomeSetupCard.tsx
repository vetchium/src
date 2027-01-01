import { CheckCircleFilled } from "@ant-design/icons";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { App, Button, Card, Flex, Tag, Typography, theme } from "antd";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import type { MyInfoResponse } from "typespec/orgs/account/account";
import {
  holds,
  ManageBilling,
  ManageOpenings,
  ManageUsers,
} from "typespec/orgs/authorization/types";
import {
  entitlements,
  FreeTier,
  isOrgPlan,
} from "typespec/orgs/subscriptions/plans";
import { orgsAPI } from "../../api/orgs";
import { paths } from "../../app/paths";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { myInfoQueryKey } from "../account/queries";
import { useOpeningSummaryQuery } from "../openings/queries";
import { planLabel } from "../subscriptions/labels";
import { useUserSummaryQuery } from "../users/queries";
import { setupSteps } from "./setupSteps";

/** The first things a new Org does, each shown to a user who may do it. It
 * leaves Home once the Org has an Opening and a second user, or when the user
 * hides it. */
export function HomeSetupCard({ me }: { me: MyInfoResponse }) {
  const { t, i18n } = useTranslation();
  const { token } = theme.useToken();
  const { message } = App.useApp();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const can = (permission: Parameters<typeof holds>[1]) =>
    holds(me.permissions, permission);
  const openings = useOpeningSummaryQuery(can(ManageOpenings));
  const users = useUserSummaryQuery(can(ManageUsers));
  const hide = useMutation({
    mutationFn: () => orgsAPI.dismissHomeSetup({}),
    onSuccess: async () => {
      void message.info(t("setup.hidden"));
      await queryClient.invalidateQueries({ queryKey: myInfoQueryKey });
    },
  });

  const steps = setupSteps({
    openings: openings.data?.counts.reduce((sum, { count }) => sum + count, 0),
    seats: users.data?.seats_in_use,
    changesPlan: can(ManageBilling),
    paid: me.plan_oid !== FreeTier,
  });
  // Wait for both counts, so a step never appears undone and then done.
  if (openings.isLoading || users.isLoading || steps.length === 0) return null;

  const number = new Intl.NumberFormat(i18n.language);
  const plan = planLabel(t, me.plan_oid);
  const held = isOrgPlan(me.plan_oid) ? entitlements[me.plan_oid] : undefined;
  const planDetail =
    held === undefined
      ? plan
      : t("setup.plan.detail", {
          plan,
          users: number.format(held.maxUsers),
          openings: number.format(held.openingsPerYear),
        });
  const targets = {
    opening: paths.newOpening,
    people: paths.members,
    plan: paths.plans,
  };

  return (
    <Card
      title={t("setup.title")}
      data-testid="home-setup"
      extra={
        <Button
          type="text"
          loading={hide.isPending}
          onClick={() => hide.mutate()}
        >
          {t("setup.hide")}
        </Button>
      }
    >
      <Flex orientation="vertical" gap="middle">
        <APIErrorAlert error={hide.error} />
        {steps.map(({ key, done }) => (
          <Flex
            key={key}
            align="center"
            justify="space-between"
            gap="middle"
            wrap
            data-testid={`setup-${key}`}
          >
            <Flex orientation="vertical">
              <Typography.Text strong>
                {t(`setup.${key}.title`)}
              </Typography.Text>
              <Typography.Text type="secondary">
                {key === "plan" ? planDetail : t(`setup.${key}.detail`)}
              </Typography.Text>
            </Flex>
            {done ? (
              <Tag
                color="success"
                icon={
                  <CheckCircleFilled
                    aria-hidden
                    style={{ color: token.colorSuccess }}
                  />
                }
              >
                {t("setup.done")}
              </Tag>
            ) : (
              <Button onClick={() => navigate(targets[key])}>
                {key === "plan" ? t("plans.see") : t(`setup.${key}.action`)}
              </Button>
            )}
          </Flex>
        ))}
      </Flex>
    </Card>
  );
}
