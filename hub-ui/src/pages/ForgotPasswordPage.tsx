import { useMutation } from "@tanstack/react-query";
import type { HomeCountryChoice } from "@vetchium/portal-ui/account-lookup";
import { localized } from "@vetchium/portal-ui/localized";
import { Alert, Button, Card, Form, Input, Space, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { RequestPasswordResetRequest } from "typespec/hub/auth/password";
import { hubAPI } from "../api/hub";
import { useIdempotencyKey } from "../api/idempotency";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { useHubHomeTenant } from "../features/regions/useHubHomeTenant";

type ForgotPasswordValues = RequestPasswordResetRequest & HomeCountryChoice;

export function ForgotPasswordPage() {
  const { t } = useTranslation();
  const key = useIdempotencyKey();
  const home = useHubHomeTenant();
  const request = useMutation({
    mutationFn: async ({
      data_country,
      location,
      ...body
    }: ForgotPasswordValues) => {
      const tenantId = await home.find(body.email_address, {
        data_country,
        location,
      });
      return hubAPI.requestPasswordReset(body, key.current(), tenantId);
    },
    onSuccess: () => key.rotate(),
  });
  return (
    <Card className="auth-card">
      <title>{t("forgotPassword.documentTitle")}</title>
      <Space orientation="vertical" size="large" className="full-width">
        <Typography.Title level={1}>
          {t("forgotPassword.title")}
        </Typography.Title>
        <Typography.Text type="secondary">
          {t("forgotPassword.description")}
        </Typography.Text>
        {request.isSuccess ? (
          <Alert
            type="success"
            showIcon
            title={t("forgotPassword.checkEmail")}
          />
        ) : (
          <>
            <APIErrorAlert error={home.shownError(request.error)} />
            <Form<ForgotPasswordValues>
              layout="vertical"
              onFinish={(values) => request.mutate(values)}
            >
              <Form.Item
                name="email_address"
                label={t("fields.email")}
                rules={[
                  {
                    required: true,
                    type: "email",
                    message: localized("validation.email"),
                  },
                ]}
              >
                <Input autoComplete="email" />
              </Form.Item>
              {home.fields(request.isPending)}
              <Button
                type="primary"
                htmlType="submit"
                block
                loading={request.isPending}
              >
                {t("forgotPassword.action")}
              </Button>
            </Form>
          </>
        )}
        <Link to="/login">{t("common.backToSignin")}</Link>
      </Space>
    </Card>
  );
}
