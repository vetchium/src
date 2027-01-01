import { useTranslation } from "react-i18next";
import { entitlements, type OrgPlan } from "typespec/orgs/subscriptions/plans";

/** What the comparison lists, in order; each has a `plans.comparison` label. */
export const planFeatures = [
  "users",
  "openings",
  "logo",
  "listings",
  "ai",
  "ticketSupport",
  "mcp",
] as const;

export type PlanFeature = (typeof planFeatures)[number];

export interface FeatureValue {
  text: string;
  included: boolean;
}

/** Returns what a plan gives for a feature, in the portal's language. */
export function usePlanFeature(
  locale: string,
): (plan: OrgPlan, key: PlanFeature) => FeatureValue {
  const { t } = useTranslation();
  const number = new Intl.NumberFormat(locale);
  const amount = (value: number): FeatureValue =>
    value > 0
      ? { text: number.format(value), included: true }
      : { text: t("plans.no"), included: false };
  const flag = (held: boolean): FeatureValue => ({
    text: t(held ? "plans.yes" : "plans.no"),
    included: held,
  });
  return (plan, key) => {
    const held = entitlements[plan];
    switch (key) {
      case "users":
        return amount(held.maxUsers);
      case "openings":
        return amount(held.openingsPerYear);
      case "logo":
        return flag(held.allowsLogo);
      case "listings":
        return flag(held.allowsListings);
      case "ai":
        return amount(held.allowsAI ? held.aiCreditsPerMonth : 0);
      // MCP support comes with the plans that have ticket support. Neither is
      // built yet, so a plan never lists one as included.
      case "ticketSupport":
      case "mcp":
        return {
          text: t(held.includesTicketSupport ? "plans.comingSoon" : "plans.no"),
          included: false,
        };
    }
  };
}
