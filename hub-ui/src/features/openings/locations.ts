import { useTranslation } from "react-i18next";
import type { OpeningSearchLocation } from "typespec/hub/openings/search";

/** Names locations as people read them, as one list in the portal language. */
export function useLocationList() {
  const { t, i18n } = useTranslation();
  return (locations: OpeningSearchLocation[]) =>
    new Intl.ListFormat(i18n.language, { type: "conjunction" }).format(
      locations.map((location) => t(`location.${location}`)),
    );
}
