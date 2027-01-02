import { EllipsisOutlined } from "@ant-design/icons";
import { Button, Dropdown } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { ReportTarget } from "typespec/hub/moderation/moderation";
import { ReportDialog } from "./ReportDialog";

/** The menu of another user's item, which holds Report alone. */
export function ReportMenu({
  target,
  label,
}: {
  target: ReportTarget;
  /** The accessible name of the menu button. */
  label: string;
}) {
  const { t } = useTranslation();
  const [reporting, setReporting] = useState(false);
  return (
    <>
      <Dropdown
        trigger={["click"]}
        menu={{
          items: [{ key: "report", label: t("moderation.report.action") }],
          onClick: () => setReporting(true),
        }}
      >
        <Button
          type="text"
          size="small"
          icon={<EllipsisOutlined />}
          aria-label={label}
          aria-haspopup="menu"
        />
      </Dropdown>
      {reporting ? (
        <ReportDialog target={target} onClose={() => setReporting(false)} />
      ) : null}
    </>
  );
}
