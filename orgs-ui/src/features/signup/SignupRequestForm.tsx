import { useMutation } from "@tanstack/react-query";
import { DataLocation } from "@vetchium/portal-ui/data-location";
import { useIdempotencyKey } from "@vetchium/portal-ui/idempotency";
import { localized } from "@vetchium/portal-ui/localized";
import { findRegion } from "@vetchium/portal-ui/region-selection";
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
import { useRef, useState } from "react";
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

const locationTranslations = {
  location: "signup.location",
  stored: "signup.stored",
  staysPut: "signup.staysPut",
  locationNames: "location",
} as const;

/** The tenants that hold `country` and accept Org signup, the preferred one
 * first. The destination tenant still decides admission. */
function eligibleRegions(country: string | undefined) {
  return countryTenants(regionTable, country).flatMap((tenantId) => {
    const region = findRegion(regionTable, tenantId);
    return region?.orgSignupEnabled ? [region] : [];
  });
}

/** Asks the tenant for the data country for the DNS instructions and the
 * private signup link. The domain fixes the address's domain, because the
 * signup claims exactly the address's domain. */
export function SignupRequestForm({ onSent }: { onSent: () => void }) {
  const { t } = useTranslation();
  const { language } = usePreferences();
  const [form] = Form.useForm<RequestValues>();
  const country = Form.useWatch("data_country", form);
  const [chosen, setChosen] = useState<string>();
  const options = eligibleRegions(country);
  const selected =
    options.find((region) => region.tenantId === chosen) ?? options[0];
  const tenantId = selected?.tenantId;
  // Before a country names the tenant, refuse only what every tenant refuses.
  const allowSpecialUseDomains =
    tenantId === undefined
      ? regionTable.tenants.some(
          (region) => orgRegionSettings(region.tenantId).allowSpecialUseDomains,
        )
      : orgRegionSettings(tenantId).allowSpecialUseDomains;
  const admittedDomain = (value: string): string | null => {
    const normalized = normalizeOrgDomain(value);
    return isOrgDomain(normalized) &&
      (allowSpecialUseDomains || !isSpecialUseDomain(normalized))
      ? normalized
      : null;
  };
  const domain = admittedDomain(Form.useWatch("domain", form) ?? "");
  const key = useIdempotencyKey();
  const lastPayload = useRef<string | null>(null);
  const signup = useMutation({
    mutationFn: ({
      request,
      tenantId,
    }: {
      request: RequestSignupRequest;
      tenantId: string;
    }) => {
      const payload = JSON.stringify([request, tenantId]);
      if (lastPayload.current !== null && lastPayload.current !== payload) {
        key.rotate();
      }
      lastPayload.current = payload;
      return orgsAPI.requestSignup(request, key.current(), tenantId);
    },
    onSuccess: () => {
      key.rotate();
      lastPayload.current = null;
      onSent();
    },
    onError: (error) => {
      if (isDefiniteRefusal(error)) key.rotate();
    },
  });

  const request = (values: RequestValues): RequestSignupRequest =>
    normalizeRequestSignupRequest({
      email_address: `${values.local_part.trim()}@${normalizeOrgDomain(values.domain)}`,
      preferred_language: language,
      data_country: values.data_country,
    });

  if (signup.isSuccess && signup.variables !== undefined) {
    const sent = signup.variables.request;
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
        onFinish={(values) => {
          if (tenantId === undefined || signup.isPending) return;
          signup.mutate({ request: request(values), tenantId });
        }}
      >
        <Form.Item
          name="data_country"
          label={t("fields.orgCountry")}
          extra={t("signup.countryHelp")}
          rules={[
            { required: true, message: localized("validation.required") },
            {
              validator: (_, value: string | undefined) =>
                value === undefined || eligibleRegions(value).length > 0
                  ? Promise.resolve()
                  : Promise.reject(localized("signup.countryNotOpen")),
            },
          ]}
        >
          <Select
            autoFocus
            showSearch={{ optionFilterProp: "label" }}
            placeholder={t("signup.countryPlaceholder")}
            options={countryOptions(language)}
            onChange={() => setChosen(undefined)}
          />
        </Form.Item>
        {selected === undefined ? null : (
          <Form.Item>
            <DataLocation
              regions={options}
              selected={selected}
              disabled={signup.isPending}
              onSelect={setChosen}
              translations={locationTranslations}
            />
          </Form.Item>
        )}
        <Form.Item
          name="domain"
          label={t("fields.domain")}
          extra={t("signup.domainHelp")}
          // Which domains are admitted depends on the tenant of the country.
          dependencies={["data_country"]}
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
          <Input autoComplete="off" inputMode="url" />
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
