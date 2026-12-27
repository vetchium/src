import { useMutation } from "@tanstack/react-query";
import type { HomeCountryChoice } from "@vetchium/portal-ui/account-lookup";
import { localized } from "@vetchium/portal-ui/localized";
import { Button, Card, Checkbox, Form, Input, Space, Typography } from "antd";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useNavigate, useSearchParams } from "react-router";
import type { LoginRequest } from "typespec/hub/auth/login";
import { hubAPI } from "../api/hub";
import { useAuth } from "../auth/AuthContext";
import { safeReturnTo } from "../auth/navigation";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { useHubHomeTenant } from "../features/regions/useHubHomeTenant";

type LoginValues = LoginRequest & HomeCountryChoice;

export function LoginPage() {
  const { t } = useTranslation();
  const auth = useAuth();
  const navigate = useNavigate();
  const [search] = useSearchParams();
  const returnTo = safeReturnTo(search.get("returnTo"));
  const home = useHubHomeTenant();
  const mutation = useMutation({
    // The region the request is sent to also issues the session, so it is
    // answered with the response rather than looked up again.
    mutationFn: async ({ data_country, location, ...request }: LoginValues) => {
      const tenantId = await home.find(request.email_address, {
        data_country,
        location,
      });
      return { tenantId, response: await hubAPI.login(request, tenantId) };
    },
  });
  if (auth.authenticated) return <Navigate replace to={returnTo} />;

  const submit = async (values: LoginValues) => {
    const attempt = auth.beginAttempt();
    let result: Awaited<ReturnType<typeof mutation.mutateAsync>>;
    try {
      result = await mutation.mutateAsync(values);
    } catch {
      return;
    }
    const { response, tenantId } = result;
    const metadata = { remembered: values.remember_me ?? false, tenantId };
    if (response.authentication_state === "totp_required") {
      if (auth.beginChallenge(response, metadata, attempt)) {
        navigate(`/login/two-factor?returnTo=${encodeURIComponent(returnTo)}`, {
          replace: true,
        });
      }
      return;
    }
    if (auth.completeAuthentication(response, metadata, { attempt })) {
      navigate(returnTo, { replace: true });
    }
  };
  return (
    <Card className="auth-card">
      <title>{t("login.documentTitle")}</title>
      <Space orientation="vertical" size="large" className="full-width">
        <div>
          <Typography.Title level={1}>{t("login.title")}</Typography.Title>
          <Typography.Text type="secondary">
            {t("login.description")}
          </Typography.Text>
        </div>
        <APIErrorAlert error={home.shownError(mutation.error)} />
        <Form<LoginValues>
          layout="vertical"
          initialValues={{ remember_me: false }}
          onFinish={(values) => void submit(values)}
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
          <Form.Item
            name="password"
            label={t("fields.password")}
            rules={[
              { required: true, message: localized("validation.required") },
            ]}
          >
            <Input.Password autoComplete="current-password" />
          </Form.Item>
          {home.fields(mutation.isPending)}
          <Form.Item name="remember_me" valuePropName="checked">
            <Checkbox>{t("login.rememberMe")}</Checkbox>
          </Form.Item>
          <Button
            type="primary"
            htmlType="submit"
            block
            loading={mutation.isPending}
          >
            {t("login.action")}
          </Button>
        </Form>
        <Space orientation="vertical">
          <Link to="/forgot-password">{t("login.forgotPassword")}</Link>
          <Typography.Text>
            {t("login.noAccount")} <Link to="/signup">{t("login.signup")}</Link>
          </Typography.Text>
        </Space>
      </Space>
    </Card>
  );
}
