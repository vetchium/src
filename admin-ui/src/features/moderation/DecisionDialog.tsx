import { useMutation, useQueryClient } from "@tanstack/react-query";
import { localized } from "@vetchium/portal-ui/localized";
import { ReasonCodeSelect } from "@vetchium/portal-ui/moderation";
import { Alert, App, Checkbox, Form, Input, Modal, Typography } from "antd";
import { useTranslation } from "react-i18next";
import type {
  Action,
  GetModerationCaseResponse,
} from "typespec/admin/moderation/moderation";
import {
  isModerationAuthorText,
  isModerationInternalNote,
  type ModerationDecisionReasonCode,
  ModerationReasonOther,
  maxModerationAuthorTextLength,
  maxModerationInternalNoteLength,
  moderationDecisionReasonCodes,
} from "typespec/common/moderation";
import { AdminPermissionRequiredError } from "typespec/problem/admin/authorization";
import {
  ModerationCaseNotFoundError,
  ModerationCaseVersionConflictError,
  ModerationStateConflictError,
} from "typespec/problem/admin/moderation";
import { getProblemType } from "../../api/client";
import { problemTranslationKey } from "../../api/problems";
import { myInfoQueryKey } from "../profile/queries";
import {
  deleteContent,
  dismissReports,
  hideContent,
  reinstateAccount,
  restoreContent,
  suspendAccount,
} from "./api";
import { useReasonNames } from "./names";
import { moderationQueryKey } from "./queries";

interface Values {
  reason_code?: ModerationDecisionReasonCode;
  author_text?: string;
  internal_note?: string;
  notify?: boolean;
}

/** Why a decision did not apply to the case as it was on screen. */
export type StaleReason =
  | "versionConflict"
  | "stateConflict"
  | "permissionLost";

const staleProblems: Readonly<Record<string, StaleReason | "gone">> = {
  [ModerationCaseVersionConflictError.type]: "versionConflict",
  [ModerationStateConflictError.type]: "stateConflict",
  [AdminPermissionRequiredError.type]: "permissionLost",
  [ModerationCaseNotFoundError.type]: "gone",
};

const takesReason = (action: Action) =>
  action === "hide" || action === "delete" || action === "suspend";

const isDangerous = (action: Action) =>
  action === "delete" || action === "suspend";

function consequenceKey(
  action: Action,
  target: GetModerationCaseResponse["target_type"],
): string {
  if (action === "suspend" || action === "reinstate")
    return `${action}${target === "org" ? "Org" : "HubUser"}`;
  if (action !== "dismiss_reports" && target === "opening")
    return `${action}Opening`;
  return action;
}

function send(
  action: Action,
  { case_id, version }: GetModerationCaseResponse,
  values: Values,
): Promise<void> {
  const note = values.internal_note?.trim();
  const base = { case_id, version, ...(note && { internal_note: note }) };
  if (action === "dismiss_reports") return dismissReports(base);
  const notify = values.notify === true;
  if (action === "restore") return restoreContent({ ...base, notify });
  if (action === "reinstate") return reinstateAccount({ ...base, notify });
  const text = values.author_text?.trim();
  const request = {
    ...base,
    notify,
    // The form requires a reason before it submits.
    reason_code: values.reason_code as ModerationDecisionReasonCode,
    ...(text && { author_text: text }),
  };
  if (action === "hide") return hideContent(request);
  if (action === "delete") return deleteContent(request);
  return suspendAccount(request);
}

/** One decision on a case, with what it does (MOD-UI-004). */
export function DecisionDialog({
  action,
  value,
  onClose,
  onStale,
}: {
  action: Action;
  value: GetModerationCaseResponse;
  onClose: () => void;
  onStale: (reason: StaleReason) => void;
}) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const reasonNames = useReasonNames();
  const [form] = Form.useForm<Values>();
  const reread = () =>
    queryClient.invalidateQueries({ queryKey: moderationQueryKey });
  const decision = useMutation({
    mutationFn: (values: Values) => send(action, value, values),
    onSuccess: async () => {
      message.success(t("moderation.dialog.done"));
      onClose();
      await reread();
    },
    onError: async (error) => {
      const stale = staleProblems[getProblemType(error) ?? ""];
      if (stale === undefined) return;
      if (stale !== "gone") onStale(stale);
      onClose();
      if (stale === "permissionLost")
        await queryClient.invalidateQueries({ queryKey: myInfoQueryKey });
      await reread();
    },
  });
  const textRule = (max: number, valid: (text: string) => boolean) => ({
    validator: (_: unknown, text: string | undefined) =>
      !text?.trim() || valid(text)
        ? Promise.resolve()
        : Promise.reject(
            localized((t) => t("moderation.dialog.tooLong", { max })),
          ),
  });

  return (
    <Modal
      open
      title={t(`moderation.actions.${action}`)}
      okText={t(`moderation.actions.${action}`)}
      cancelText={t("common.cancel")}
      okButtonProps={{ danger: isDangerous(action) }}
      cancelButtonProps={{ disabled: decision.isPending }}
      confirmLoading={decision.isPending}
      closable={!decision.isPending}
      onCancel={() => {
        if (!decision.isPending) onClose();
      }}
      onOk={() => form.submit()}
    >
      <Typography.Paragraph>
        {t(
          `moderation.consequences.${consequenceKey(action, value.target_type)}`,
        )}
      </Typography.Paragraph>
      {decision.isError && (
        <Alert
          type="error"
          showIcon
          title={t(problemTranslationKey(decision.error, {}))}
          style={{ marginBlockEnd: 16 }}
        />
      )}
      <Form<Values>
        form={form}
        layout="vertical"
        requiredMark={false}
        onFinish={(values) => decision.mutate(values)}
      >
        {takesReason(action) && (
          <>
            <Form.Item
              name="reason_code"
              label={t("moderation.dialog.reason")}
              rules={[
                {
                  required: true,
                  message: localized("moderation.dialog.reasonRequired"),
                },
              ]}
            >
              <ReasonCodeSelect
                codes={moderationDecisionReasonCodes}
                names={reasonNames}
              />
            </Form.Item>
            <Form.Item
              name="author_text"
              label={t("moderation.dialog.authorText")}
              dependencies={["reason_code"]}
              rules={[
                ({ getFieldValue }) => ({
                  validator: (_: unknown, text: string | undefined) =>
                    getFieldValue("reason_code") !== ModerationReasonOther ||
                    text?.trim()
                      ? Promise.resolve()
                      : Promise.reject(
                          localized("moderation.dialog.authorTextRequired"),
                        ),
                }),
                textRule(maxModerationAuthorTextLength, isModerationAuthorText),
              ]}
            >
              <Input.TextArea autoSize={{ minRows: 2, maxRows: 8 }} />
            </Form.Item>
          </>
        )}
        <Form.Item
          name="internal_note"
          label={t("moderation.dialog.internalNote")}
          rules={[
            textRule(maxModerationInternalNoteLength, isModerationInternalNote),
          ]}
        >
          <Input.TextArea autoSize={{ minRows: 2, maxRows: 8 }} />
        </Form.Item>
        {action !== "dismiss_reports" && (
          <Form.Item name="notify" valuePropName="checked" noStyle>
            <Checkbox>{t("moderation.dialog.notify")}</Checkbox>
          </Form.Item>
        )}
      </Form>
    </Modal>
  );
}
