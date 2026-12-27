import { FilterOutlined } from "@ant-design/icons";
import { OpeningTagSelect } from "@vetchium/portal-ui/opening-tags";
import { matchingSuggestions } from "@vetchium/portal-ui/suggestions";
import {
  Alert,
  Badge,
  Button,
  Card,
  Col,
  Empty,
  Flex,
  Form,
  Input,
  InputNumber,
  Row,
  Select,
  Space,
  Spin,
  Switch,
  Typography,
} from "antd";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import type {
  OpeningEducation,
  OpeningEmploymentType,
  OpeningWorkArrangement,
} from "typespec/common/openings";
import type { PublicOrg } from "typespec/hub/openings/public";
import {
  type OpeningSearchPostedWithinDays,
  OpeningSearchPostedWithinDaysValues,
  type OpeningSearchSort,
  type SearchOpeningsRequest,
  SortIdealJobMatch,
  SortNewest,
} from "typespec/hub/openings/search";
import type { FrontendLocale } from "typespec/hub/types";
import { IdealJobMissingError } from "typespec/problem/hub/openings";
import { isProblem } from "../api/client";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { NoIndex } from "../components/common/NoIndex";
import { useLocationList } from "../features/openings/locations";
import { OpeningCard } from "../features/openings/OpeningCard";
import {
  useOpeningOrgSuggestions,
  useOpeningSearchQuery,
  useOpeningTags,
} from "../features/openings/queries";
import {
  filtersFromParams,
  type OpeningSearchFilters,
  paramsFromFilters,
} from "../features/openings/searchParams";
import { useMyInfoQuery } from "../features/profile/queries";
import { countryOptions } from "../i18n/countries";

const workArrangements: readonly OpeningWorkArrangement[] = [
  "on_site",
  "hybrid",
  "remote",
];
const employmentTypes: readonly OpeningEmploymentType[] = [
  "full_time",
  "part_time",
  "contract",
  "internship",
];
const educationLevels: readonly OpeningEducation[] = [
  "secondary",
  "bachelor",
  "master",
  "doctorate",
];

// Filters behind "More filters"; the keyword stays in view.
function moreFiltersCount(filters: OpeningSearchFilters): number {
  return [
    filters.org_domain,
    filters.tag_oids,
    filters.work_countries,
    filters.work_arrangements,
    filters.employment_types,
    filters.posted_within_days,
    filters.experience_years,
    filters.education_level,
    filters.salary_disclosed,
  ].filter((value) => value !== undefined).length;
}

export function OpeningSearchPage() {
  const { t, i18n } = useTranslation();
  const locale = i18n.language as FrontendLocale;
  const [search, setSearch] = useSearchParams();
  const myInfo = useMyInfoQuery();
  const idealJobSaved = myInfo.data?.ideal_job !== undefined;
  // Until my-info answers, a match sort in the URL is kept but not sent.
  const filters = filtersFromParams(search, idealJobSaved || myInfo.isPending);
  // Paging restarts whenever the search changes, however the URL changed.
  const searchKey = paramsFromFilters(filters).toString();
  const [paging, setPaging] = useState({
    searchKey,
    pages: [undefined] as (string | undefined)[],
  });
  const pages = paging.searchKey === searchKey ? paging.pages : [undefined];
  const pageKey = pages[pages.length - 1];
  const setPages = (next: (string | undefined)[]) =>
    setPaging({ searchKey, pages: next });

  const [keyword, setKeyword] = useState(filters.keyword ?? "");
  const [shownKeyword, setShownKeyword] = useState(filters.keyword);
  if (shownKeyword !== filters.keyword) {
    setShownKeyword(filters.keyword);
    setKeyword(filters.keyword ?? "");
  }
  const [keywordTooShort, setKeywordTooShort] = useState(false);
  const [showMore, setShowMore] = useState(moreFiltersCount(filters) > 0);

  const change = (next: Partial<OpeningSearchFilters>) =>
    setSearch(paramsFromFilters({ ...filters, ...next }), { replace: true });

  const request: SearchOpeningsRequest = {
    ...filters,
    ...(pageKey !== undefined && { pagination_key: pageKey }),
  };
  const result = useOpeningSearchQuery(
    request,
    !(myInfo.isPending && filters.sort !== undefined),
  );
  // A failed read of the same page again keeps what the page already shows. A
  // saved ideal job that is gone makes a match-sorted page meaningless.
  const idealJobMissing =
    result.isError && isProblem(result.error, IdealJobMissingError.type);
  const results = idealJobMissing ? undefined : result.data;
  const missing = results?.unavailable_locations ?? [];
  const resultsHeading = useRef<HTMLHeadingElement>(null);
  // A retry can remove its own button: any success removes the error's, and
  // only an answer from every location removes the warning's. The focus then
  // goes to the results, unless the user has moved it elsewhere meanwhile.
  const retry = async (
    button: HTMLElement,
    pressed: "error" | "warning",
    read: () => ReturnType<typeof result.refetch>,
  ) => {
    const next = await read();
    const gone =
      next.isSuccess &&
      (pressed === "error" || next.data.unavailable_locations.length === 0);
    const focused = document.activeElement;
    if (gone && (focused === button || focused === document.body)) {
      resultsHeading.current?.focus();
    }
  };
  const tags = useOpeningTags();
  const countries = countryOptions(locale);
  const locationList = useLocationList();
  const filtered = Object.keys(filters).some((field) => field !== "sort");
  const hiddenCount = moreFiltersCount(filters);

  return (
    <Space orientation="vertical" size="large" className="full-width">
      <NoIndex />
      <title>{t("openingSearch.documentTitle")}</title>
      <div>
        <Typography.Title level={1}>
          {t("openingSearch.title")}
        </Typography.Title>
        <Typography.Text type="secondary">
          {t("openingSearch.description")}
        </Typography.Text>
      </div>
      <Card>
        <Flex vertical gap="middle">
          <Flex gap="small" wrap align="start">
            <Flex vertical gap="small" style={{ flex: "1 1 280px" }}>
              <Input.Search
                aria-label={t("openingSearch.keyword")}
                placeholder={t("openingSearch.keywordPlaceholder")}
                enterButton={t("openingSearch.search")}
                allowClear
                value={keyword}
                status={keywordTooShort ? "error" : undefined}
                onChange={(event) => {
                  setKeyword(event.target.value);
                  setKeywordTooShort(false);
                }}
                onSearch={(value) => {
                  const trimmed = value.trim();
                  const size = [...trimmed].length;
                  setKeywordTooShort(size === 1 || size > 200);
                  if (size === 1 || size > 200) return;
                  change({ keyword: size === 0 ? undefined : trimmed });
                }}
              />
              {keywordTooShort && (
                <Typography.Text type="danger">
                  {t("openingSearch.keywordLength")}
                </Typography.Text>
              )}
            </Flex>
            <Badge count={hiddenCount} size="small">
              <Button
                icon={<FilterOutlined aria-hidden />}
                aria-expanded={showMore}
                onClick={() => setShowMore((open) => !open)}
              >
                {t("openingSearch.moreFilters")}
              </Button>
            </Badge>
          </Flex>
          {showMore && (
            <Form layout="vertical" component="div">
              <Row gutter={[16, 0]}>
                <Col xs={24} md={12} lg={8}>
                  <Form.Item
                    label={t("openingSearch.org")}
                    htmlFor="opening-search-org"
                  >
                    <OrgPicker
                      id="opening-search-org"
                      value={filters.org_domain}
                      onChange={(value) => change({ org_domain: value })}
                      known={result.data?.openings.map((entry) => entry.org)}
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12} lg={8}>
                  <Form.Item
                    label={t("openingSearch.tags")}
                    htmlFor="opening-search-tags"
                    extra={t("openingSearch.tagsHelp")}
                  >
                    <OpeningTagSelect
                      id="opening-search-tags"
                      value={filters.tag_oids}
                      onChange={(value) =>
                        change({
                          tag_oids: value.length > 0 ? value : undefined,
                        })
                      }
                      locale={i18n.language}
                      catalog={tags.catalog}
                      placeholder={t("openingSearch.any")}
                      unavailable={
                        tags.failed ? t("orgPage.tagsUnavailable") : undefined
                      }
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12} lg={8}>
                  <Form.Item
                    label={t("openingSearch.countries")}
                    htmlFor="opening-search-countries"
                    extra={t("openingSearch.countriesHelp")}
                  >
                    <Select<string[]>
                      id="opening-search-countries"
                      mode="multiple"
                      maxCount={10}
                      allowClear
                      showSearch={{ optionFilterProp: "label" }}
                      placeholder={t("openingSearch.any")}
                      options={countries}
                      value={filters.work_countries ?? []}
                      onChange={(value) =>
                        change({
                          work_countries: value.length > 0 ? value : undefined,
                        })
                      }
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12} lg={8}>
                  <Form.Item
                    label={t("orgPage.fields.workArrangement")}
                    htmlFor="opening-search-arrangement"
                  >
                    <Select<OpeningWorkArrangement[]>
                      id="opening-search-arrangement"
                      mode="multiple"
                      allowClear
                      placeholder={t("openingSearch.any")}
                      options={workArrangements.map((value) => ({
                        value,
                        label: t(`orgPage.workArrangements.${value}`),
                      }))}
                      value={filters.work_arrangements ?? []}
                      onChange={(value) =>
                        change({
                          work_arrangements:
                            value.length > 0 ? value : undefined,
                        })
                      }
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12} lg={8}>
                  <Form.Item
                    label={t("orgPage.fields.employmentType")}
                    htmlFor="opening-search-employment"
                  >
                    <Select<OpeningEmploymentType[]>
                      id="opening-search-employment"
                      mode="multiple"
                      allowClear
                      placeholder={t("openingSearch.any")}
                      options={employmentTypes.map((value) => ({
                        value,
                        label: t(`orgPage.employmentTypes.${value}`),
                      }))}
                      value={filters.employment_types ?? []}
                      onChange={(value) =>
                        change({
                          employment_types:
                            value.length > 0 ? value : undefined,
                        })
                      }
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12} lg={8}>
                  <Form.Item
                    label={t("openingSearch.posted")}
                    htmlFor="opening-search-posted"
                  >
                    <Select<OpeningSearchPostedWithinDays>
                      id="opening-search-posted"
                      allowClear
                      placeholder={t("openingSearch.anyTime")}
                      options={OpeningSearchPostedWithinDaysValues.map(
                        (value) => ({
                          value,
                          label: t(`openingSearch.postedWithin.${value}`),
                        }),
                      )}
                      value={filters.posted_within_days}
                      onChange={(value?: OpeningSearchPostedWithinDays) =>
                        change({ posted_within_days: value })
                      }
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12} lg={8}>
                  <Form.Item
                    label={t("openingSearch.experience")}
                    htmlFor="opening-search-experience"
                    extra={t("openingSearch.experienceHelp")}
                  >
                    <InputNumber<number>
                      id="opening-search-experience"
                      min={0}
                      max={50}
                      precision={0}
                      placeholder={t("openingSearch.any")}
                      value={filters.experience_years ?? null}
                      onChange={(value) =>
                        change({ experience_years: value ?? undefined })
                      }
                      style={{ width: "100%" }}
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12} lg={8}>
                  <Form.Item
                    label={t("openingSearch.education")}
                    htmlFor="opening-search-education"
                    extra={t("openingSearch.educationHelp")}
                  >
                    <Select<OpeningEducation>
                      id="opening-search-education"
                      allowClear
                      placeholder={t("openingSearch.any")}
                      options={educationLevels.map((value) => ({
                        value,
                        label: t(`orgPage.education.${value}`),
                      }))}
                      value={filters.education_level}
                      onChange={(value?: OpeningEducation) =>
                        change({ education_level: value })
                      }
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12} lg={8}>
                  <Form.Item
                    label={t("openingSearch.salary")}
                    htmlFor="opening-search-salary"
                  >
                    <Switch
                      id="opening-search-salary"
                      checked={filters.salary_disclosed === true}
                      onChange={(checked) =>
                        change({ salary_disclosed: checked || undefined })
                      }
                    />
                  </Form.Item>
                </Col>
              </Row>
            </Form>
          )}
        </Flex>
      </Card>
      <Flex gap="small" align="center" justify="end" wrap>
        {!idealJobSaved && !myInfo.isPending && (
          <Typography.Text type="secondary">
            {t("openingSearch.matchNeedsIdealJob")}{" "}
            <Link to="/settings/preferences">
              {t("openingSearch.addIdealJob")}
            </Link>
          </Typography.Text>
        )}
        <Flex gap="small" align="center" wrap style={{ maxWidth: "100%" }}>
          <label htmlFor="opening-search-sort">
            {t("openingSearch.sortBy")}
          </label>
          <Select<OpeningSearchSort>
            id="opening-search-sort"
            aria-describedby={
              idealJobSaved ? "opening-search-match-shared" : undefined
            }
            value={filters.sort ?? SortNewest}
            onChange={(value) =>
              change({
                sort: value === SortIdealJobMatch ? value : undefined,
              })
            }
            options={[
              { value: SortNewest, label: t("openingSearch.sortNewest") },
              {
                value: SortIdealJobMatch,
                label: t("openingSearch.sortMatch"),
                disabled: !idealJobSaved,
              },
            ]}
            popupMatchSelectWidth={false}
            style={{ maxWidth: "100%" }}
          />
        </Flex>
      </Flex>
      {idealJobSaved && (
        <Typography.Paragraph
          id="opening-search-match-shared"
          type="secondary"
          style={{ textAlign: "end", marginBottom: 0 }}
        >
          {t("openingSearch.matchShared")}
        </Typography.Paragraph>
      )}
      {idealJobMissing ? (
        <Alert
          type="info"
          showIcon
          title={t("openingSearch.idealJobMissing")}
          description={
            <Link to="/settings/preferences">
              {t("openingSearch.addIdealJob")}
            </Link>
          }
        />
      ) : (
        result.isError && (
          <Flex vertical gap="small" align="flex-start">
            <APIErrorAlert error={result.error} />
            {/* The warning below has its own retry. */}
            {results !== undefined && missing.length === 0 && (
              <Button
                loading={result.isFetching}
                onClick={(event) =>
                  retry(event.currentTarget, "error", () => result.refetch())
                }
              >
                {t("common.retry")}
              </Button>
            )}
          </Flex>
        )
      )}
      {missing.length > 0 && (
        <Alert
          type="warning"
          showIcon
          title={t("openingSearch.missingTitle", {
            locations: locationList(missing),
          })}
          description={
            <Flex vertical gap="small" align="flex-start">
              {t("openingSearch.missingDescription")}
              <Button
                loading={result.isFetching}
                onClick={(event) =>
                  retry(
                    event.currentTarget,
                    "warning",
                    result.tryMissingLocations,
                  )
                }
              >
                {t("common.retry")}
              </Button>
            </Flex>
          }
        />
      )}
      {result.isPending && (
        <Flex gap="small" align="center" justify="center">
          <Spin />
          <Typography.Text type="secondary">
            {t("openingSearch.loading")}
          </Typography.Text>
        </Flex>
      )}
      {results && (
        <>
          <Typography.Title level={2} ref={resultsHeading} tabIndex={-1}>
            {t("openingSearch.results")}
          </Typography.Title>
          {results.openings.length === 0 ? (
            <Empty description={t("openingSearch.empty")}>
              {filtered && (
                <Button
                  onClick={() =>
                    setSearch(
                      paramsFromFilters(
                        filters.sort === undefined
                          ? {}
                          : { sort: filters.sort },
                      ),
                      { replace: true },
                    )
                  }
                >
                  {t("openingSearch.clearFilters")}
                </Button>
              )}
            </Empty>
          ) : (
            <Flex vertical gap="middle">
              {results.openings.map(({ org, opening }) => (
                <OpeningCard
                  key={`${org.domain}/${opening.opening_number}`}
                  opening={opening}
                  domain={org.domain}
                  org={org}
                />
              ))}
            </Flex>
          )}
          <Space>
            {pages.length > 1 && (
              <Button onClick={() => setPages(pages.slice(0, -1))}>
                {t("openingSearch.previous")}
              </Button>
            )}
            {results.next_pagination_key && (
              <Button
                onClick={() =>
                  setPages([...pages, results.next_pagination_key])
                }
              >
                {t("openingSearch.next")}
              </Button>
            )}
          </Space>
        </>
      )}
    </Space>
  );
}

/**
 * One Org, suggested as the user types. The URL keeps only the domain, so a
 * chosen Org is named from what the page has seen.
 */
function OrgPicker({
  id,
  value,
  onChange,
  known,
}: {
  id: string;
  value: string | undefined;
  onChange: (domain: string | undefined) => void;
  known: PublicOrg[] | undefined;
}) {
  const { t } = useTranslation();
  const [typed, setTyped] = useState("");
  const { suggestions, settled } = useOpeningOrgSuggestions(typed);
  const label = (org: PublicOrg) =>
    t("openingSearch.orgOption", {
      name: org.display_name,
      domain: org.domain,
    });
  const seen = useRef(new Map<string, string>());
  for (const org of [...(known ?? []), ...(suggestions.data?.orgs ?? [])])
    seen.current.set(org.domain, label(org));
  const options = matchingSuggestions(
    suggestions.data?.orgs ?? [],
    typed,
    (org) => [org.display_name, org.domain],
  ).map((org) => ({ value: org.domain, label: label(org) }));
  // Only while nothing is typed: first in the list, Enter would pick it.
  if (
    value !== undefined &&
    typed.trim() === "" &&
    !options.some((option) => option.value === value)
  )
    options.unshift({ value, label: seen.current.get(value) ?? value });
  const typedSize = [...typed.trim()].length;
  const locationList = useLocationList();
  const missing = suggestions.data?.unavailable_locations ?? [];
  return (
    <Select<string>
      id={id}
      allowClear
      value={value}
      onSelect={() => setTyped("")}
      onChange={(next?: string) => {
        setTyped("");
        onChange(next || undefined);
      }}
      placeholder={t("openingSearch.orgPlaceholder")}
      options={options}
      loading={suggestions.isFetching || !settled}
      notFoundContent={
        typedSize < 2 ? (
          t("openingSearch.orgTypeMore")
        ) : suggestions.isFetching || !settled ? (
          <Spin size="small" />
        ) : suggestions.isError ? (
          t("openingSearch.orgsUnavailable")
        ) : (
          t("openingSearch.orgNoneFound")
        )
      }
      showSearch={{ filterOption: false, onSearch: setTyped }}
      popupMatchSelectWidth={false}
      // Inside the popup, which would cover a note below the field.
      popupRender={(menu) => (
        <Flex vertical gap="small">
          {menu}
          {missing.length > 0 && (
            <Typography.Text
              type="secondary"
              role="status"
              style={{ maxWidth: 320, paddingInline: 12, paddingBottom: 8 }}
            >
              {t("openingSearch.orgsMissing", {
                locations: locationList(missing),
              })}
            </Typography.Text>
          )}
        </Flex>
      )}
    />
  );
}
