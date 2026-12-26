import { useMutation } from "@tanstack/react-query";
import { useIdempotencyKey } from "@vetchium/portal-ui/idempotency";
import { localized } from "@vetchium/portal-ui/localized";
import { countryTenants } from "@vetchium/portal-ui/regions";
import {
  Alert,
  Button,
  Flex,
  Form,
  Input,
  Select,
  Space,
  Steps,
  Typography,
} from "antd";
import { useTranslation } from "react-i18next";
import type { CountryCode } from "typespec/common/localization";
import {
  normalizeRequestSignupRequest,
  type RequestSignupRequest,
  signupDomain,
  validateRequestSignupRequest,
} from "typespec/orgs/auth/signup";
import {
  isOrgDomain,
  isSpecialUseDomain,
  normalizeOrgDomain,
} from "typespec/orgs/types";
import { isDefiniteRefusal } from "../../api/client";
import { orgsAPI } from "../../api/orgs";
import { usePreferences } from "../../app/preferences";
import { orgRegionSettings, regionTable } from "../../app/regions";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { countryOptions } from "../account/countryOptions";

interface RequestValues {
  domain: string;
  local_part: string;
  data_country: CountryCode;
}

const localPartID = "signup-local-part";

/** Asks the chosen region for the DNS instructions and the private signup
 * link. The domain comes first and fixes the address's domain, because the
 * signup claims exactly the address's domain. */
export function SignupRequestForm({
  tenantId,
  onSent,
  onSubmittingChange,
}: {
  tenantId: string | undefined;
  onSent: () => void;
  onSubmittingChange: (submitting: boolean) => void;
}) {
  const { t } = useTranslation();
  const { language } = usePreferences();
  const allowSpecialUseDomains =
    tenantId === undefined
      ? false
      : orgRegionSettings(tenantId).allowSpecialUseDomains;
  const [form] = Form.useForm<RequestValues>();
  const admittedDomain = (value: string): string | null => {
    const normalized = normalizeOrgDomain(value);
    return isOrgDomain(normalized) &&
      (allowSpecialUseDomains || !isSpecialUseDomain(normalized))
      ? normalized
      : null;
  };
  const domain = admittedDomain(Form.useWatch("domain", form) ?? "");
  const key = useIdempotencyKey();
  const signup = useMutation({
    mutationFn: (request: RequestSignupRequest) => {
      if (tenantId === undefined) throw new Error("Region is required");
      onSubmittingChange(true);
      return orgsAPI.requestSignup(request, key.current(), tenantId);
    },
    onSuccess: () => {
      key.rotate();
      onSent();
    },
    onError: (error) => {
      if (isDefiniteRefusal(error)) key.rotate();
    },
    onSettled: () => onSubmittingChange(false),
  });

  const request = (values: RequestValues): RequestSignupRequest =>
    normalizeRequestSignupRequest({
      email_address: `${values.local_part.trim()}@${normalizeOrgDomain(values.domain)}`,
      preferred_language: language,
      data_country: values.data_country,
    });

  if (signup.isSuccess && signup.variables !== undefined) {
    const sent = signup.variables;
    return (
      <Flex orientation="vertical" gap="middle" data-testid="signup-sent">
        <Alert
          type="success"
          showIcon
          title={t("signup.sent.title")}
          description={t("signup.sent.description", {
            email: sent.email_address,
          })}
        />
        <Typography.Paragraph>
          <Typography.Text strong>{t("signup.sent.dnsTitle")}</Typography.Text>{" "}
          {t("signup.sent.dnsBody", {
            domain: signupDomain(sent.email_address),
          })}
        </Typography.Paragraph>
        <Typography.Paragraph>
          <Typography.Text strong>{t("signup.sent.linkTitle")}</Typography.Text>{" "}
          {t("signup.sent.linkBody")}
        </Typography.Paragraph>
        <Typography.Paragraph type="secondary">
          {t("signup.sent.next")}
        </Typography.Paragraph>
      </Flex>
    );
  }

  const shownDomain = domain ?? t("signup.steps.yourDomain");
  return (
    <Flex orientation="vertical" gap="middle">
      <APIErrorAlert error={signup.error} />
      <Form<RequestValues>
        form={form}
        layout="vertical"
        disabled={tenantId === undefined}
        onFinish={(values) => signup.mutate(request(values))}
      >
        <Form.Item
          name="domain"
          label={t("fields.domain")}
          extra={t("signup.domainHelp")}
          rules={[
            { required: true, message: localized("validation.required") },
            {
              validator: (_, value: string | undefined) => {
                if (value === undefined || value === "") {
                  return Promise.resolve();
                }
                if (admittedDomain(value) !== null) return Promise.resolve();
                return Promise.reject(
                  localized(
                    isOrgDomain(normalizeOrgDomain(value))
                      ? "validation.specialUseDomain"
                      : "validation.domain",
                  ),
                );
              },
            },
          ]}
        >
          <Input autoComplete="off" inputMode="url" autoFocus />
        </Form.Item>
        <Form.Item
          label={t("signup.emailLabel")}
          htmlFor={localPartID}
          required
          extra={t("signup.emailHelp")}
        >
          <Space.Compact block>
            <Form.Item
              name="local_part"
              noStyle
              dependencies={["domain"]}
              rules={[
                { required: true, message: localized("validation.required") },
                ({ getFieldValue }) => ({
                  validator: (_, value: string | undefined) => {
                    if (value === undefined || value === "") {
                      return Promise.resolve();
                    }
                    if (value.includes("@")) {
                      return Promise.reject(localized("validation.localPart"));
                    }
                    // Dependency revalidation runs before this component
                    // re-renders, so read the domain from the form.
                    const current = admittedDomain(
                      String(getFieldValue("domain") ?? ""),
                    );
                    // An invalid domain is reported on its own field.
                    if (current === null) return Promise.resolve();
                    const fields = validateRequestSignupRequest(
                      request({
                        domain: current,
                        local_part: value,
                        data_country: getFieldValue("data_country"),
                      }),
                    );
                    return fields.includes("email_address")
                      ? Promise.reject(localized("validation.email"))
                      : Promise.resolve();
                  },
                }),
              ]}
            >
              <Input
                id={localPartID}
                autoComplete="off"
                disabled={domain === null}
              />
            </Form.Item>
            <Space.Addon data-testid="signup-email-domain">
              @{shownDomain}
            </Space.Addon>
          </Space.Compact>
        </Form.Item>
        <Form.Item
          name="data_country"
          label={t("fields.orgCountry")}
          extra={t("signup.countryHelp")}
          rules={[
            { required: true, message: localized("validation.required") },
          ]}
        >
          <Select
            showSearch={{ optionFilterProp: "label" }}
            options={countryOptions(language).filter(({ value }) =>
              countryTenants(regionTable, value).includes(tenantId ?? ""),
            )}
          />
        </Form.Item>
        <Typography.Paragraph strong>
          {t("signup.steps.title")}
        </Typography.Paragraph>
        <div data-testid="signup-steps">
          <Steps
            orientation="vertical"
            size="small"
            items={[
              {
                status: "wait",
                title: t("signup.steps.emails.title"),
                content: t("signup.steps.emails.content", {
                  domain: shownDomain,
                }),
              },
              {
                status: "wait",
                title: t("signup.steps.record.title"),
                content: t("signup.steps.record.content", {
                  domain: shownDomain,
                }),
              },
              {
                status: "wait",
                title: t("signup.steps.complete.title"),
                content: t("signup.steps.complete.content"),
              },
            ]}
          />
        </div>
        <Button
          type="primary"
          htmlType="submit"
          block
          loading={signup.isPending}
        >
          {t("signup.action")}
        </Button>
      </Form>
    </Flex>
  );
}
