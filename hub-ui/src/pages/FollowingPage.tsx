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
  // Each change reads the other field from the address bar, not from this
  // render: a key pressed right after a region change must keep that region.
  // React Router hands a functional update the params of the last render, so
  // only the location itself holds the newest value.
  const update = (next: { region?: string; text?: string }) => {
    const current = new URLSearchParams(window.location.search);
    const updated = new URLSearchParams(current);
    updated.set(
      "region",
      next.region ??
        regionFromSearchParams(regionTable, current) ??
        session?.tenantId ??
        "",
    );
    const q = next.text ?? current.get("q") ?? "";
    if (q === "") updated.delete("q");
    else updated.set("q", q);
    setParams(updated, { replace: true });
  };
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
