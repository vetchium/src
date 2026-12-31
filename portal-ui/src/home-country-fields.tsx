import { Alert, Form, Select, Space } from "antd";
import { useTranslation } from "react-i18next";
import type { CountryCode } from "typespec/common/localization";
import { localized } from "./localized.tsx";
import { findRegion } from "./region-selection.ts";
import { countryTenants, type RegionTable } from "./regions.ts";

export interface HomeCountryTranslations {
  /** Why the page asks. */
  notice: string;
  country: string;
  countryPlaceholder: string;
  countryRequired: string;
  location: string;
  locationPlaceholder: string;
  locationRequired: string;
  /** The key prefix of location names, before `.<location>`. */
  locationNames: string;
}

/**
 * The `data_country` and `location` fields of a `Form`, for a page to show
 * when no tenant can look accounts up (CS-LOG-006). The location is asked only
 * for a country with several tenants.
 */
export function HomeCountryFields({
  table,
  countries,
  disabled,
  translations,
}: {
  table: RegionTable;
  countries: readonly { value: CountryCode; label: string }[];
  disabled?: boolean;
  translations: HomeCountryTranslations;
}) {
  const { t } = useTranslation();
  const form = Form.useFormInstance();
  const country = Form.useWatch<CountryCode | undefined>("data_country", form);
  const tenants = countryTenants(table, country);
  return (
    <Space orientation="vertical" className="full-width">
      <Alert type="warning" showIcon title={t(translations.notice)} />
      <div>
        <Form.Item
          name="data_country"
          label={t(translations.country)}
          rules={[
            {
              required: true,
              message: localized(translations.countryRequired),
            },
          ]}
        >
          <Select
            showSearch={{ optionFilterProp: "label" }}
            placeholder={t(translations.countryPlaceholder)}
            options={[...countries]}
            disabled={disabled}
            onChange={() => form.resetFields(["location"])}
          />
        </Form.Item>
        {tenants.length > 1 ? (
          <Form.Item
            name="location"
            label={t(translations.location)}
            rules={[
              {
                required: true,
                message: localized(translations.locationRequired),
              },
            ]}
          >
            <Select
              placeholder={t(translations.locationPlaceholder)}
              disabled={disabled}
              options={tenants.map((tenantId) => {
                const location = findRegion(table, tenantId)?.location ?? "";
                return {
                  value: location,
                  label: t(`${translations.locationNames}.${location}`),
                };
              })}
            />
          </Form.Item>
        ) : null}
      </div>
    </Space>
  );
}
