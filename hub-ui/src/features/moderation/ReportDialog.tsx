import { useMutation } from "@tanstack/react-query";
import { localized } from "@vetchium/portal-ui/localized";
import { ReasonCodeSelect } from "@vetchium/portal-ui/moderation";
import { Button, Form, Input, Modal, Result } from "antd";
import { useTranslation } from "react-i18next";
import {
  isModerationReportNote,
  ModerationReasonOther,
  type ModerationReportReasonCode,
  maxModerationReportNoteLength,
  moderationReportReasonCodes,
} from "typespec/common/moderation";
import type {
  ReportRequest,
  ReportTarget,
} from "typespec/hub/moderation/moderation";
import { useActionKey } from "../../api/actionKey";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { reportContent } from "./api";
import { useReasonNames } from "./reasons";

interface Values {
  reason_code: ModerationReportReasonCode;
  note?: string;
}

/** Reports one item. Mount it to open it; each mount starts a new report. */
export function ReportDialog({
  target,
  onClose,
}: {
  target: ReportTarget;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const names = useReasonNames();
  const withKey = useActionKey();
  const [form] = Form.useForm<Values>();
  const reason = Form.useWatch("reason_code", form);
  const send = useMutation({
    mutationFn: (request: ReportRequest) =>
      withKey(JSON.stringify(request), (key) => reportContent(request, key)),
  });
  const submit = (values: Values) => {
    const note = values.note?.trim();
    send.mutate({
      target,
      reason_code: values.reason_code,
      ...(note && { note }),
    });
  };
  return (
    <Modal
      open
      title={send.isSuccess ? null : t("moderation.report.title")}
      onCancel={onClose}
      footer={
        send.isSuccess ? (
          <Button onClick={onClose}>{t("common.close")}</Button>
        ) : (
          <>
            <Button onClick={onClose}>{t("common.cancel")}</Button>
            <Button
              type="primary"
              loading={send.isPending}
              onClick={() => form.submit()}
            >
              {t("moderation.report.send")}
            </Button>
          </>
        )
      }
    >
      {send.isSuccess ? (
        <Result
          status="success"
          title={t("moderation.report.sent")}
          subTitle={t("moderation.report.noReply")}
        />
      ) : (
        <Form<Values> form={form} layout="vertical" onFinish={submit}>
          {send.error ? <APIErrorAlert error={send.error} /> : null}
          <Form.Item
            name="reason_code"
            label={t("moderation.report.reason")}
            rules={[
              { required: true, message: localized("validation.required") },
            ]}
          >
            <ReasonCodeSelect
              codes={moderationReportReasonCodes}
              names={names}
            />
          </Form.Item>
          <Form.Item
            name="note"
            label={t("moderation.report.note")}
            required={reason === ModerationReasonOther}
            dependencies={["reason_code"]}
            rules={[
              ({ getFieldValue }) => ({
                validator: async (_, value?: string) => {
                  const note = value?.trim() ?? "";
                  if (note === "") {
                    if (
                      getFieldValue("reason_code") !== ModerationReasonOther
                    ) {
                      return;
                    }
                    throw localized("validation.required");
                  }
                  if (!isModerationReportNote(note)) {
                    throw localized((translate) =>
                      translate("moderation.report.noteTooLong", {
                        max: maxModerationReportNoteLength,
                      }),
                    );
                  }
                },
              }),
            ]}
          >
            <Input.TextArea rows={4} />
          </Form.Item>
        </Form>
      )}
    </Modal>
  );
}
