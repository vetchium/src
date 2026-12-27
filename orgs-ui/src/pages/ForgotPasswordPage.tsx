import { useMutation } from "@tanstack/react-query";
import type { HomeCountryChoice } from "@vetchium/portal-ui/account-lookup";
import { useIdempotencyKey } from "@vetchium/portal-ui/idempotency";
import { localized } from "@vetchium/portal-ui/localized";
import { Alert, Button, Card, Flex, Form, Input, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import {
  normalizeRequestPasswordResetRequest,
  type RequestPasswordResetRequest,
} from "typespec/orgs/auth/password";
import { isOrgDomain, normalizeOrgDomain } from "typespec/orgs/types";
import { isDefiniteRefusal } from "../api/client";
import { orgsAPI } from "../api/orgs";
import { loginPath } from "../app/paths";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { useOrgHomeTenant } from "../features/regions/useOrgHomeTenant";

type ForgotPasswordValues = RequestPasswordResetRequest & HomeCountryChoice;

export function ForgotPasswordPage() {
  const { t } = useTranslation();
  const [searchParams] = useSearchParams();
  const prefilledDomain = normalizeOrgDomain(searchParams.get("domain") ?? "");
  const key = useIdempotencyKey();
  const home = useOrgHomeTenant();
  const request = useMutation({
    mutationFn: async ({
      data_country,
      location,
      ...values
    }: ForgotPasswordValues) => {
      const body = normalizeRequestPasswordResetRequest(values);
      const tenantId = await home.find(body.domain, { data_country, location });
      return orgsAPI.requestPasswordReset(body, key.current(), tenantId);
    },
    onSuccess: () => key.rotate(),
    onError: (error) => {
      if (isDefiniteRefusal(error)) key.rotate();
    },
  });
  return (
    <Card className="auth-card">
      <title>{t("forgotPassword.documentTitle")}</title>
      <Flex orientation="vertical" gap="large">
        <div>
          <Typography.Title level={1}>
            {t("forgotPassword.title")}
          </Typography.Title>
          <Typography.Text type="secondary">
            {t("forgotPassword.description")}
          </Typography.Text>
        </div>
        {request.isSuccess ? (
          <div data-testid="forgot-password-sent">
            <Alert
              type="success"
              showIcon
              title={t("forgotPassword.checkEmail")}
            />
          </div>
        ) : (
          <>
            <APIErrorAlert error={home.shownError(request.error)} />
            <Form<ForgotPasswordValues>
              layout="vertical"
              initialValues={{ domain: prefilledDomain }}
              onFinish={(values) => request.mutate(values)}
            >
              <Form.Item
                name="domain"
                label={t("fields.domain")}
                rules={[
                  { required: true, message: localized("validation.required") },
                  {
                    validator: (_, value: string | undefined) =>
                      value === undefined ||
                      value === "" ||
                      isOrgDomain(normalizeOrgDomain(value))
                        ? Promise.resolve()
                        : Promise.reject(localized("validation.domain")),
                  },
                ]}
              >
                <Input
                  autoComplete="organization"
                  autoCapitalize="none"
                  spellCheck={false}
                />
              </Form.Item>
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
                <Input autoComplete="username" inputMode="email" />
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
        <Link
          to={loginPath(
            request.variables === undefined
              ? isOrgDomain(prefilledDomain)
                ? prefilledDomain
                : undefined
              : normalizeOrgDomain(request.variables.domain),
          )}
        >
          {t("common.backToSignIn")}
        </Link>
      </Flex>
    </Card>
  );
}
