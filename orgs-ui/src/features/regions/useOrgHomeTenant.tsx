import {
  AccountDirectoryUnavailableError,
  type HomeCountryChoice,
  homeTenant,
} from "@vetchium/portal-ui/account-lookup";
import { HomeCountryFields } from "@vetchium/portal-ui/home-country-fields";
import { useState } from "react";
import { orgsAPI } from "../../api/orgs";
import { usePreferences } from "../../app/preferences";
import { regionTable } from "../../app/regions";
import { countryOptions } from "../account/countryOptions";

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
 * Finds the tenant that a signed-out form's domain signs in to. `fields` is
 * what the form shows when no tenant can look domains up, and nothing else.
 */
export function useOrgHomeTenant() {
  const [directoryDown, setDirectoryDown] = useState(false);
  const { language } = usePreferences();
  return {
    find: (domain: string, choice: HomeCountryChoice) =>
      homeTenant(
        regionTable,
        (tenantId, signal) => orgsAPI.findOrg({ domain }, tenantId, signal),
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
