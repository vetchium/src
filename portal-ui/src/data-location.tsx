import { Form, Select, Typography } from "antd";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import type { PortalRegion } from "./regions.ts";

export interface DataLocationTranslations {
  /** Label of the location field. */
  location: string;
  /** Where the data is stored, interpolating `location`. */
  stored: string;
  /** That a later edit of the profile does not move the data. */
  staysPut?: string;
  /** The key prefix of location names, before `.<location>`. */
  locationNames: string;
}

/**
 * Where signup stores the data of the chosen country (CS-SGN-001). The
 * location is a choice only when `regions`, the tenants that can take this
 * signup, has several.
 */
export function DataLocation({
  regions,
  selected,
  onSelect,
  disabled,
  translations,
}: {
  regions: readonly PortalRegion[];
  selected: PortalRegion;
  onSelect: (tenantId: string) => void;
  disabled?: boolean;
  translations: DataLocationTranslations;
}) {
  const { t } = useTranslation();
  const id = useId();
  const name = (region: PortalRegion) =>
    t(`${translations.locationNames}.${region.location}`);
  return (
    <div>
      {regions.length > 1 ? (
        <Form.Item label={t(translations.location)} htmlFor={id}>
          <Select
            id={id}
            disabled={disabled}
            value={selected.tenantId}
            onChange={onSelect}
            options={regions.map((region) => ({
              value: region.tenantId,
              label: name(region),
            }))}
          />
        </Form.Item>
      ) : null}
      <Typography.Paragraph
        type="secondary"
        data-testid="signup-location"
        style={{ marginBottom: 0 }}
      >
        {t(translations.stored, { location: name(selected) })}
        {translations.staysPut === undefined
          ? null
          : ` ${t(translations.staysPut)}`}
      </Typography.Paragraph>
    </div>
  );
}
