import { regionFromSearchParams } from "@vetchium/portal-ui/region-selection";
import { Card, Flex, Typography } from "antd";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useNavigationType, useSearchParams } from "react-router";
import { regionTable } from "../app/regions";
import { useAuth } from "../auth/AuthContext";
import { FollowingTab } from "../features/follows/FollowingTab";
import { UserSearch } from "../features/follows/UserSearch";

/** The search fields a URL holds. A region the table does not know falls
 * back to the session's own. */
function fieldsFromURL(params: URLSearchParams, ownRegion: string) {
  return {
    region: regionFromSearchParams(regionTable, params) ?? ownRegion,
    text: params.get("q") ?? "",
  };
}

/**
 * Finds users to follow in one region and lists the users the caller follows
 * (PST-UI-033). The region and the words stay in `?region=` and `?q=`.
 */
export function FollowingPage() {
  const { t } = useTranslation();
  const { session } = useAuth();
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const navigationType = useNavigationType();
  const ownRegion = session?.tenantId ?? "";
  // The fields keep their own state: the router renders a URL change in a
  // transition, and a text box whose value waits for one loses the caret
  // and keys typed meanwhile. Each change writes the URL as well.
  const [fields, setFields] = useState(() => fieldsFromURL(params, ownRegion));
  const write = (next: { region: string; text: string }) => {
    setFields(next);
    const updated = new URLSearchParams({ region: next.region });
    if (next.text !== "") updated.set("q", next.text);
    setParams(updated, { replace: true });
  };
  // Back, Forward, and links to this page set the fields from the URL; the
  // page's own replacements already match them.
  const seenKey = useRef(location.key);
  useEffect(() => {
    if (seenKey.current === location.key) return;
    seenKey.current = location.key;
    if (navigationType === "REPLACE") return;
    setFields(fieldsFromURL(params, ownRegion));
  }, [location.key, navigationType, params, ownRegion]);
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
        region={fields.region}
        text={fields.text}
        onRegionChange={(tenantId) => write({ ...fields, region: tenantId })}
        onTextChange={(value) => write({ ...fields, text: value })}
      />
      <Card title={t("followingPage.listTitle")}>
        <FollowingTab variant="page" />
      </Card>
    </Flex>
  );
}
