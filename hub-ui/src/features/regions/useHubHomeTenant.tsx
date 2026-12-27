import {
  AccountDirectoryUnavailableError,
  type HomeCountryChoice,
  homeTenant,
} from "@vetchium/portal-ui/account-lookup";
import { HomeCountryFields } from "@vetchium/portal-ui/home-country-fields";
import { useState } from "react";
import { hubAPI } from "../../api/hub";
import { usePreferences } from "../../app/PreferencesContext";
import { regionTable } from "../../app/regions";
import { countryOptions } from "../../i18n/countries";

const translations = {
  notice: "homeCountry.notice",
  country: "homeCountry.country",
  countryPlaceholder: "homeCountry.countryPlaceholder",
  countryRequired: "homeCountry.countryRequired",
  location: "homeCountry.location",
  locationPlaceholder: "homeCountry.locationPlaceholder",
  locationRequired: "homeCountry.locationRequired",
  locationNames: "location",
} as const;

/**
 * Finds the tenant that a signed-out form's address signs in to. `fields` is
 * what the form shows when no tenant can look accounts up, and nothing else.
 */
export function useHubHomeTenant() {
  const [directoryDown, setDirectoryDown] = useState(false);
  const { language } = usePreferences();
  return {
    find: (email_address: string, choice: HomeCountryChoice) =>
      homeTenant(
        regionTable,
        (tenantId, signal) =>
          hubAPI.findHubAccount({ email_address }, tenantId, signal),
        choice,
        setDirectoryDown,
      ),
    /** The error to show: the fields already explain an unavailable
     * directory. */
    shownError: (error: unknown) =>
      error instanceof AccountDirectoryUnavailableError ? null : error,
    fields: (disabled: boolean) =>
      directoryDown ? (
        <HomeCountryFields
          table={regionTable}
          countries={countryOptions(language)}
          disabled={disabled}
          translations={translations}
        />
      ) : null,
  };
}
