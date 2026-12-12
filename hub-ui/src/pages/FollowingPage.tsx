import { regionFromSearchParams } from "@vetchium/portal-ui/region-selection";
import { Card, Flex, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";
import { regionTable } from "../app/regions";
import { useAuth } from "../auth/AuthContext";
import { FollowingTab } from "../features/follows/FollowingTab";
import { UserSearch } from "../features/follows/UserSearch";

/**
 * Finds users to follow in one region and lists the users the caller follows
 * (PST-UI-033). The region and the words stay in `?region=` and `?q=`.
 */
export function FollowingPage() {
  const { t } = useTranslation();
  const { session } = useAuth();
  const [params, setParams] = useSearchParams();
  // A region the table does not know falls back to the session's own.
  const region =
    regionFromSearchParams(regionTable, params) ?? session?.tenantId ?? "";
  const text = params.get("q") ?? "";
  const update = (next: { region?: string; text?: string }) =>
    setParams(
      (current) => {
        const updated = new URLSearchParams(current);
        updated.set("region", next.region ?? region);
        const q = next.text ?? text;
        if (q === "") updated.delete("q");
        else updated.set("q", q);
        return updated;
      },
      { replace: true },
    );
  return (
    <Flex vertical gap="large">
      <title>{t("followingPage.documentTitle")}</title>
      <div>
        <Typography.Title level={1}>
          {t("followingPage.title")}
        </Typography.Title>
        <Typography.Text type="secondary">
          {t("followingPage.description")}
        </Typography.Text>
      </div>
      <UserSearch
        region={region}
        text={text}
        onRegionChange={(tenantId) => update({ region: tenantId })}
        onTextChange={(value) => update({ text: value })}
      />
      <Card title={t("followingPage.listTitle")}>
        <FollowingTab variant="page" />
      </Card>
    </Flex>
  );
}
