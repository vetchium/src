import { keepPreviousData, useQuery } from "@tanstack/react-query";
import {
  type OpeningTagCatalogState,
  useOpeningTagCatalog,
} from "@vetchium/portal-ui/opening-tags";
import { useEffect, useRef, useState } from "react";
import type { ListOrgOpeningsRequest } from "typespec/hub/openings/public";
import type {
  SearchOpeningsRequest,
  SuggestOpeningOrgsRequest,
} from "typespec/hub/openings/search";
import { hubAPI } from "../../api/hub";

export function useOrgOpeningsQuery(
  request: ListOrgOpeningsRequest,
  enabled = true,
) {
  return useQuery({
    queryKey: ["hub", "org-openings", request],
    queryFn: () => hubAPI.listOrgOpenings(request),
    retry: false,
    enabled,
    // The page renders its filters from the answer, so a filter change keeps
    // them, and any open dropdown, mounted while the next answer loads.
    placeholderData: keepPreviousData,
  });
}

export function useOrgOpeningQuery(
  domain: string,
  openingNumber: number,
  enabled = true,
) {
  return useQuery({
    queryKey: ["hub", "org-opening", domain, openingNumber],
    queryFn: () =>
      hubAPI.getOrgOpening({ domain, opening_number: openingNumber }),
    retry: false,
    enabled,
  });
}

const openingTagsQueryKey = ["hub", "opening-tags"] as const;

export function useOpeningTags(): OpeningTagCatalogState {
  return useOpeningTagCatalog(openingTagsQueryKey, hubAPI.listOpeningTags);
}

/** Saving a new ideal job invalidates these, since a cached match-sorted
 * page and its pagination key reflect the old one. */
export const openingSearchQueryKey = ["hub", "opening-search"] as const;

export function useOpeningSearchQuery(
  request: SearchOpeningsRequest,
  enabled = true,
) {
  const retryUnavailable = useRef(false);
  const query = useQuery({
    queryKey: [...openingSearchQueryKey, request],
    queryFn: () => {
      const retry = retryUnavailable.current;
      retryUnavailable.current = false;
      return hubAPI.searchOpenings(
        retry ? { ...request, retry_unavailable: true } : request,
      );
    },
    retry: false,
    enabled,
  });
  /** Reads the same page again and asks the locations that did not answer,
   * paused ones too. */
  const tryMissingLocations = () => {
    retryUnavailable.current = true;
    return query.refetch();
  };
  return { ...query, tryMissingLocations };
}

const suggestionDelayMs = 300;

/**
 * Orgs whose name or domain matches `typed` once typing pauses; asks nothing
 * outside the API's 2–100 character query. `settled` is false while typing
 * has not paused, so no answer yet reflects the text.
 */
export function useOpeningOrgSuggestions(typed: string) {
  const [query, setQuery] = useState(typed.trim());
  useEffect(() => {
    const timer = setTimeout(() => setQuery(typed.trim()), suggestionDelayMs);
    return () => clearTimeout(timer);
  }, [typed]);
  const size = [...query].length;
  const request: SuggestOpeningOrgsRequest = { query };
  const suggestions = useQuery({
    queryKey: ["hub", "opening-org-suggestions", request],
    queryFn: () => hubAPI.suggestOpeningOrgs(request),
    retry: false,
    enabled: size >= 2 && size <= 100,
  });
  return { suggestions, settled: query === typed.trim() };
}
