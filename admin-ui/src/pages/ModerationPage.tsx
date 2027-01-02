import { useMutation } from "@tanstack/react-query";
import { useDateTimeFormat } from "@vetchium/portal-ui/date-time";
import { localized } from "@vetchium/portal-ui/localized";
import { ReasonCodeSelect, reasonText } from "@vetchium/portal-ui/moderation";
import {
  Alert,
  Button,
  Card,
  Col,
  Empty,
  Flex,
  Form,
  Input,
  Row,
  Select,
  Space,
  Spin,
  Statistic,
  Table,
  Tag,
  Typography,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useNavigate, useSearchParams } from "react-router";
import {
  ModerateContent,
  SuspendAccounts,
  ViewModeration,
} from "typespec/admin/authorization/types";
import {
  caseStates,
  type ModerationCase,
  moderationStatuses,
  validateOpenModerationCaseRequest,
} from "typespec/admin/moderation/moderation";
import {
  moderationDecisionReasonCodes,
  moderationTargetTypes,
} from "typespec/common/moderation";
import { ModerationTargetNotFoundError } from "typespec/problem/admin/moderation";
import { problemTranslationKey } from "../api/problems";
import { openModerationCase } from "../features/moderation/api";
import {
  type CaseFilters,
  filterSearch,
  listRequest,
  readFilters,
} from "../features/moderation/filters";
import {
  targetName,
  targetOwner,
  useReasonNames,
} from "../features/moderation/names";
import {
  useCaseCountsQuery,
  useCasesQuery,
} from "../features/moderation/queries";
import { usePageKey } from "../features/moderation/usePageKey";
import { useMyInfoQuery } from "../features/profile/queries";

export function ModerationPage() {
  const { t } = useTranslation();
  const { dateTime } = useDateTimeFormat();
  const { data: me } = useMyInfoQuery();
  const allowed = me?.permissions.includes(ViewModeration) === true;
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();
  const filters = readFilters(searchParams);
  const page = usePageKey();
  const reasonNames = useReasonNames();
  const counts = useCaseCountsQuery(allowed);
  const query = useCasesQuery(listRequest(filters, page.key), allowed);
  if (me === undefined) return <Spin size="large" />;
  if (!allowed) return <Navigate replace to="/" />;

  const setFilters = (next: CaseFilters) =>
    void navigate({ search: filterSearch(next) });
  const filtered = filterSearch(filters) !== "";
  const canOpen =
    me.permissions.includes(ModerateContent) ||
    me.permissions.includes(SuspendAccounts);

  const columns: ColumnsType<ModerationCase> = [
    {
      title: t("moderation.columns.item"),
      key: "item",
      render: (_, value) => (
        // Narrow enough on a phone that the status shows beside it.
        <Flex vertical style={{ maxWidth: "min(360px, 48vw)" }}>
          <Link to={`/moderation/${value.case_id}`}>
            <Typography.Text
              ellipsis
              style={{ color: "inherit", display: "block" }}
            >
              {targetName(value) ||
                t(`moderation.types.${value.target_type}`, {
                  defaultValue: value.target_type,
                })}
            </Typography.Text>
          </Link>
          <Typography.Text type="secondary">
            {[
              t(`moderation.types.${value.target_type}`, {
                defaultValue: value.target_type,
              }),
              targetOwner(value),
            ]
              .filter(Boolean)
              .join(" · ")}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t("moderation.columns.status"),
      key: "status",
      render: (_, value) => (
        <Tag>
          {t(`moderation.statuses.${value.status}`, {
            defaultValue: value.status,
          })}
        </Tag>
      ),
    },
    {
      title: t("moderation.columns.reports"),
      key: "reports",
      render: (_, value) =>
        t("moderation.reportCount", {
          open: value.open_reports,
          total: value.total_reports,
        }),
    },
    {
      title: t("moderation.columns.reasons"),
      key: "reasons",
      render: (_, value) => (
        <Flex vertical>
          {value.reason_codes.map((code) => (
            <span key={code}>{reasonText(code, reasonNames.code(code))}</span>
          ))}
        </Flex>
      ),
    },
    {
      title: t("moderation.columns.activity"),
      key: "activity",
      render: (_, value) => dateTime(value.last_activity_at),
    },
  ];

  return (
    <Space orientation="vertical" size="large" style={{ width: "100%" }}>
      <Typography.Title level={1}>{t("moderation.title")}</Typography.Title>
      <Row gutter={[12, 12]}>
        {moderationTargetTypes.map((type) => (
          <Col key={type} xs={12} sm={8} xl={4}>
            <Link to={{ search: filterSearch({ state: "open", type }) }}>
              <Card size="small" hoverable style={{ height: "100%" }}>
                <Statistic
                  title={t(`moderation.types.${type}`)}
                  value={counts.data?.[type] ?? "–"}
                />
              </Card>
            </Link>
          </Col>
        ))}
      </Row>
      <OpenCaseForm disabled={!canOpen} />
      <Flex gap="small" wrap>
        <Select
          aria-label={t("moderation.filters.state")}
          popupMatchSelectWidth={false}
          value={filters.state}
          onChange={(state) => setFilters({ ...filters, state })}
          options={[
            ...caseStates.map((state) => ({
              value: state,
              label: t(`moderation.states.${state}`),
            })),
            { value: "all" as const, label: t("moderation.filters.allStates") },
          ]}
        />
        <Select
          aria-label={t("moderation.filters.type")}
          popupMatchSelectWidth={false}
          value={filters.type ?? null}
          onChange={(type) =>
            setFilters({ ...filters, type: type ?? undefined })
          }
          options={[
            { value: null, label: t("moderation.filters.anyType") },
            ...moderationTargetTypes.map((type) => ({
              value: type,
              label: t(`moderation.types.${type}`),
            })),
          ]}
        />
        <Select
          aria-label={t("moderation.filters.status")}
          popupMatchSelectWidth={false}
          value={filters.status ?? null}
          onChange={(status) =>
            setFilters({ ...filters, status: status ?? undefined })
          }
          options={[
            { value: null, label: t("moderation.filters.anyStatus") },
            ...moderationStatuses.map((status) => ({
              value: status,
              label: t(`moderation.statuses.${status}`),
            })),
          ]}
        />
        <ReasonCodeSelect
          aria-label={t("moderation.filters.reason")}
          allowClear
          placeholder={t("moderation.filters.anyReason")}
          codes={moderationDecisionReasonCodes}
          names={reasonNames}
          value={filters.reason ?? null}
          onChange={(reason) =>
            setFilters({ ...filters, reason: reason ?? undefined })
          }
          style={{ minWidth: 200, maxWidth: "100%" }}
        />
      </Flex>
      {query.isError ? (
        <Alert
          type="error"
          showIcon
          title={t(problemTranslationKey(query.error, {}, "common.loadError"))}
          action={
            <Space>
              <Button onClick={() => void query.refetch()}>
                {t("common.retry")}
              </Button>
              {page.key && (
                <Button onClick={page.first}>
                  {t("moderation.firstPage")}
                </Button>
              )}
            </Space>
          }
        />
      ) : (
        <Card>
          <Table
            rowKey="case_id"
            loading={query.isFetching && query.data === undefined}
            dataSource={query.data?.cases ?? []}
            columns={columns}
            pagination={false}
            scroll={{ x: "max-content" }}
            locale={{
              emptyText: query.data ? (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description={t(
                    filtered ? "moderation.emptyFiltered" : "moderation.empty",
                  )}
                />
              ) : (
                " "
              ),
            }}
          />
          <Flex justify="end" gap="small" style={{ marginBlockStart: 16 }}>
            <Button disabled={page.key === undefined} onClick={page.previous}>
              {t("common.previous")}
            </Button>
            <Button
              disabled={
                !query.data?.next_pagination_key || query.isPlaceholderData
              }
              onClick={() => {
                const next = query.data?.next_pagination_key;
                if (next) page.next(next);
              }}
            >
              {t("common.next")}
            </Button>
          </Flex>
        </Card>
      )}
    </Space>
  );
}

/** Opens the case of an item or account that a reference names (MOD-CAS-006). */
function OpenCaseForm({ disabled }: { disabled: boolean }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const open = useMutation({
    mutationFn: (reference: string) => openModerationCase({ reference }),
    onSuccess: (value) => void navigate(`/moderation/${value.case_id}`),
  });
  return (
    <Flex vertical gap="small" style={{ maxWidth: 560 }}>
      <Form<{ reference: string }>
        layout="vertical"
        disabled={disabled}
        requiredMark={false}
        onFinish={({ reference }) => open.mutate(reference.trim())}
      >
        <Form.Item
          label={t("moderation.openCase.label")}
          style={{ marginBlockEnd: 0 }}
        >
          <Flex gap="small" align="start">
            <Form.Item
              name="reference"
              style={{ flex: 1, marginBlockEnd: 0, minWidth: 0 }}
              rules={[
                {
                  validator: (_, value: string | undefined) =>
                    validateOpenModerationCaseRequest({
                      reference: value ?? "",
                    }).length === 0
                      ? Promise.resolve()
                      : Promise.reject(
                          localized("moderation.errors.invalidReference"),
                        ),
                },
              ]}
            >
              <Input aria-label={t("moderation.openCase.label")} />
            </Form.Item>
            <Button htmlType="submit" loading={open.isPending}>
              {t("moderation.openCase.action")}
            </Button>
          </Flex>
        </Form.Item>
      </Form>
      {disabled && (
        <Typography.Text type="secondary">
          {t("moderation.openCase.needs", {
            first: t(`permissions.${ModerateContent}.name`),
            second: t(`permissions.${SuspendAccounts}.name`),
          })}
        </Typography.Text>
      )}
      {open.isError && (
        <Alert
          type="error"
          showIcon
          title={t(
            problemTranslationKey(open.error, {
              [ModerationTargetNotFoundError.type]:
                "moderation.errors.targetNotFound",
            }),
          )}
        />
      )}
    </Flex>
  );
}
