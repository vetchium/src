import { Button } from "antd";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { holds, ManageBilling } from "typespec/orgs/authorization/types";
import { paths } from "../../app/paths";
import { useMyInfoQuery } from "../account/queries";

/** Opens Plans for people who may change the plan; nothing for others. */
export function SeePlansButton({
  primary = false,
  small = false,
}: {
  primary?: boolean;
  small?: boolean;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const canChangePlan = useCanChangePlan();
  if (!canChangePlan) return null;
  return (
    <Button
      type={primary ? "primary" : "default"}
      size={small ? "small" : "middle"}
      onClick={() => navigate(paths.plans)}
    >
      {t("plans.see")}
    </Button>
  );
}

/** Whether the signed-in user may change the plan, to word a nudge. */
export function useCanChangePlan(): boolean {
  const { data: me } = useMyInfoQuery();
  return me !== undefined && holds(me.permissions, ManageBilling);
}
