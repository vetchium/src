import { FlagOutlined } from "@ant-design/icons";
import { Button } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { ReportTarget } from "typespec/hub/moderation/moderation";
import { ReportDialog } from "./ReportDialog";

/** Report on a page that has no item menu: an Opening and an Org. */
export function ReportButton({ target }: { target: ReportTarget }) {
  const { t } = useTranslation();
  const [reporting, setReporting] = useState(false);
  return (
    <>
      <Button
        type="text"
        size="small"
        icon={<FlagOutlined />}
        onClick={() => setReporting(true)}
      >
        {t("moderation.report.action")}
      </Button>
      {reporting ? (
        <ReportDialog target={target} onClose={() => setReporting(false)} />
      ) : null}
    </>
  );
}
