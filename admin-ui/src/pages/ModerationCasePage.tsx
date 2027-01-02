import { getProblemType } from "@vetchium/portal-ui/api";
import { useDateTimeFormat } from "@vetchium/portal-ui/date-time";
import { reasonText } from "@vetchium/portal-ui/moderation";
import { SidePanel } from "@vetchium/portal-ui/shell";
import {
  Alert,
  Breadcrumb,
  Button,
  Card,
  Col,
  Descriptions,
  Flex,
  Row,
  Skeleton,
  Space,
  Spin,
  Tag,
  Typography,
  theme,
} from "antd";
import { Fragment, type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useParams } from "react-router";
import { ViewModeration } from "typespec/admin/authorization/types";
import {
  type Action,
  type GetModerationCaseResponse,
  isModerationCaseID,
} from "typespec/admin/moderation/moderation";
import { ModerationCaseNotFoundError } from "typespec/problem/admin/moderation";
import { problemTranslationKey } from "../api/problems";
import { offeredActions } from "../features/moderation/actions";
import { CaseTargetView } from "../features/moderation/CaseTargetView";
import {
  DecisionDialog,
  type StaleReason,
} from "../features/moderation/DecisionDialog";
import { useReasonNames } from "../features/moderation/names";
import { useCaseQuery } from "../features/moderation/queries";
import { usePageKey } from "../features/moderation/usePageKey";
import { useMyInfoQuery } from "../features/profile/queries";

export function ModerationCasePage() {
  const { t } = useTranslation();
  const { caseId = "" } = useParams();
  const { data: me } = useMyInfoQuery();
  const allowed = me?.permissions.includes(ViewModeration) === true;
  const page = usePageKey();
  const valid = isModerationCaseID(caseId);
  const query = useCaseQuery(
    { case_id: caseId, ...(page.key && { pagination_key: page.key }) },
    allowed && valid,
  );
  if (me === undefined) return <Spin size="large" />;
  if (!allowed) return <Navigate replace to="/" />;

  const notFound =
    !valid || getProblemType(query.error) === ModerationCaseNotFoundError.type;
  const crumbs = (
    <Breadcrumb
      items={[{ title: <Link to="/moderation">{t("moderation.title")}</Link> }]}
    />
  );
  if (notFound || (query.isError && query.data === undefined)) {
    return (
      <Flex vertical gap="large">
        {crumbs}
        <Alert
          type={notFound ? "warning" : "error"}
          showIcon
          title={t(
            notFound
              ? "moderation.case.notFound"
              : problemTranslationKey(query.error, {}, "common.loadError"),
          )}
          action={
            !notFound && (
              <Button onClick={() => void query.refetch()}>
                {t("common.retry")}
              </Button>
            )
          }
        />
      </Flex>
    );
  }
  if (query.data === undefined) return <Skeleton active />;
  return (
    <Flex vertical gap="large">
      {crumbs}
      <Case
        // A different case starts without the dialog or the notice of this one.
        key={query.data.case_id}
        value={query.data}
        permissions={me.permissions}
        page={page}
        pending={query.isPlaceholderData}
        reread={() => void query.refetch()}
      />
    </Flex>
  );
}

function Case({
  value,
  permissions,
  page,
  pending,
  reread,
}: {
  value: GetModerationCaseResponse;
  permissions: readonly string[];
  page: ReturnType<typeof usePageKey>;
  pending: boolean;
  reread: () => void;
}) {
  const { t } = useTranslation();
  const { dateTime } = useDateTimeFormat();
  const { token } = theme.useToken();
  const reasonNames = useReasonNames();
  const [action, setAction] = useState<Action>();
  const [stale, setStale] = useState<StaleReason>();
  const actions = offeredActions(value, permissions);
  const type = t(`moderation.types.${value.target_type}`, {
    defaultValue: value.target_type,
  });
  const reason = (code: string) => reasonText(code, reasonNames.code(code));
  const divided = {
    borderBlockStart: `1px solid ${token.colorSplit}`,
    paddingBlockStart: token.paddingSM,
  };
  const words = (label: string, text: string) => (
    <div style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
      <Typography.Text type="secondary">{label}: </Typography.Text>
      {text}
    </div>
  );

  return (
    <>
      <Space wrap align="center">
        <Typography.Title
          level={1}
          style={{ margin: 0, overflowWrap: "anywhere" }}
        >
          {type}
        </Typography.Title>
        <Tag>
          {t(`moderation.statuses.${value.status}`, {
            defaultValue: value.status,
          })}
        </Tag>
        <Tag color={value.state === "open" ? "processing" : undefined}>
          {t(`moderation.states.${value.state}`, {
            defaultValue: value.state,
          })}
        </Tag>
      </Space>
      {stale && (
        <Alert
          type="warning"
          showIcon
          closable={{ onClose: () => setStale(undefined) }}
          title={t(`moderation.errors.${stale}`)}
        />
      )}
      <Row gutter={[24, 24]}>
        <Col xs={24} lg={16}>
          <Flex vertical gap="large">
            <CaseTargetView value={value} onImageError={reread} />
            <Card title={t("moderation.case.reports")}>
              {value.reports.length === 0 ? (
                <Typography.Text type="secondary">
                  {t("moderation.case.noReports")}
                </Typography.Text>
              ) : (
                <Flex vertical gap="small">
                  {value.reports.map((report, index) => (
                    <Flex
                      key={report.report_id}
                      vertical
                      style={index === 0 ? undefined : divided}
                    >
                      <Flex justify="space-between" gap="small" wrap>
                        <Typography.Text strong>
                          {reason(report.reason_code)}
                        </Typography.Text>
                        <Tag>
                          {t(`moderation.reportStates.${report.state}`, {
                            defaultValue: report.state,
                          })}
                        </Tag>
                      </Flex>
                      {report.note && (
                        <div
                          style={{
                            whiteSpace: "pre-wrap",
                            overflowWrap: "anywhere",
                          }}
                        >
                          {report.note}
                        </div>
                      )}
                      <Typography.Text type="secondary">
                        {t("moderation.case.reportedBy", {
                          handle: `@${report.reporter_handle}`,
                        })}
                        {" · "}
                        {dateTime(report.created_at)}
                      </Typography.Text>
                    </Flex>
                  ))}
                </Flex>
              )}
              {(page.key || value.next_pagination_key) && (
                <Flex
                  justify="end"
                  gap="small"
                  style={{ marginBlockStart: token.margin }}
                >
                  <Button disabled={!page.key} onClick={page.previous}>
                    {t("common.previous")}
                  </Button>
                  <Button
                    disabled={!value.next_pagination_key || pending}
                    onClick={() => {
                      if (value.next_pagination_key)
                        page.next(value.next_pagination_key);
                    }}
                  >
                    {t("common.next")}
                  </Button>
                </Flex>
              )}
            </Card>
            <Card title={t("moderation.case.decisions")}>
              {value.decisions.length === 0 ? (
                <Typography.Text type="secondary">
                  {t("moderation.case.noDecisions")}
                </Typography.Text>
              ) : (
                <Flex vertical gap="small">
                  {value.decisions.map((decision, index) => (
                    <Flex
                      key={decision.decision_id}
                      vertical
                      style={index === 0 ? undefined : divided}
                    >
                      <Typography.Text strong>
                        {[
                          t(`moderation.decided.${decision.action}`, {
                            defaultValue: decision.action,
                          }),
                          decision.reason_code && reason(decision.reason_code),
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </Typography.Text>
                      {decision.author_text &&
                        words(
                          t("moderation.case.authorText"),
                          decision.author_text,
                        )}
                      {decision.internal_note &&
                        words(
                          t("moderation.case.internalNote"),
                          decision.internal_note,
                        )}
                      <Typography.Text
                        type="secondary"
                        style={{ overflowWrap: "anywhere" }}
                      >
                        {[
                          decision.decided_by_email,
                          dateTime(decision.decided_at),
                          decision.notify &&
                            t("moderation.case.authorNotified"),
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </Typography.Text>
                    </Flex>
                  ))}
                </Flex>
              )}
            </Card>
          </Flex>
        </Col>
        <Col xs={24} lg={8}>
          <SidePanel>
            <Card>
              <Flex vertical gap="middle">
                <Facts
                  items={[
                    // The card of an account names it already.
                    ...(!value.account && value.target.handle
                      ? [
                          {
                            label: t("moderation.case.handle"),
                            value: `@${value.target.handle}`,
                          },
                        ]
                      : []),
                    ...(!value.account && value.target.domain
                      ? [
                          {
                            label: t("moderation.case.domain"),
                            value: value.target.domain,
                          },
                        ]
                      : []),
                    {
                      label: t("moderation.columns.reports"),
                      value: t("moderation.reportCount", {
                        open: value.open_reports,
                        total: value.total_reports,
                      }),
                    },
                    {
                      label: t("moderation.case.openedAt"),
                      value: dateTime(value.created_at),
                    },
                    {
                      label: t("moderation.case.lastActivity"),
                      value: dateTime(value.last_activity_at),
                    },
                  ]}
                />
                {actions.map(({ action, missing }) => (
                  <Fragment key={action}>
                    <Button
                      block
                      danger={action === "delete" || action === "suspend"}
                      disabled={missing !== undefined}
                      onClick={() => {
                        setStale(undefined);
                        setAction(action);
                      }}
                    >
                      {t(`moderation.actions.${action}`)}
                    </Button>
                    {missing && (
                      <Typography.Text type="secondary">
                        {t("moderation.case.needs", {
                          permission: t(`permissions.${missing}.name`),
                        })}
                      </Typography.Text>
                    )}
                  </Fragment>
                ))}
              </Flex>
            </Card>
          </SidePanel>
        </Col>
      </Row>
      {action && (
        <DecisionDialog
          action={action}
          value={value}
          onClose={() => setAction(undefined)}
          onStale={setStale}
        />
      )}
    </>
  );
}

function Facts({ items }: { items: { label: string; value: ReactNode }[] }) {
  return (
    <Descriptions
      size="small"
      column={1}
      colon={false}
      layout="vertical"
      items={items.map((item) => ({
        key: item.label,
        label: item.label,
        children: (
          <Typography.Paragraph
            ellipsis={{ rows: 2 }}
            style={{ marginBlockEnd: 0, overflowWrap: "anywhere" }}
          >
            {item.value}
          </Typography.Paragraph>
        ),
      }))}
    />
  );
}
