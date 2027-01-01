import { Card, Flex, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { aiCreditsPerMonth, GoldTier } from "typespec/orgs/subscriptions/plans";
import {
  SeePlansButton,
  useCanChangePlan,
} from "../subscriptions/SeePlansButton";

/** Takes the place of AI controls for an Org whose plan lacks AI and that
 * has no purchased credits left. */
export function AIUpgradeCard() {
  const { t, i18n } = useTranslation();
  const canChangePlan = useCanChangePlan();
  const number = new Intl.NumberFormat(i18n.language);
  return (
    <Card title={t("ai.upgrade.title")} data-testid="ai-upgrade">
      <Flex vertical gap="middle" align="start">
        <Typography.Text>{t("ai.upgrade.intro")}</Typography.Text>
        <Typography>
          <ul>
            <li>{t("ai.upgrade.drafting")}</li>
            <li>
              {t("ai.upgrade.monthly", {
                credits: number.format(aiCreditsPerMonth(GoldTier)),
              })}
            </li>
            <li>{t("ai.upgrade.packs")}</li>
          </ul>
        </Typography>
        {canChangePlan ? (
          <SeePlansButton primary />
        ) : (
          <Typography.Text type="secondary">
            {t("ai.upgrade.askBilling")}
          </Typography.Text>
        )}
      </Flex>
    </Card>
  );
}
