import {
  ClockCircleOutlined,
  CopyOutlined,
  DeleteOutlined,
  EditOutlined,
} from "@ant-design/icons";
import { useDateTimeFormat } from "@vetchium/portal-ui/date-time";
import { useIdempotencyKey } from "@vetchium/portal-ui/idempotency";
import { localized } from "@vetchium/portal-ui/localized";
import { OpeningView } from "@vetchium/portal-ui/openings";
import { SidePanel } from "@vetchium/portal-ui/shell";
import {
  Alert,
  App,
  Badge,
  Button,
  Card,
  Checkbox,
  Col,
  Descriptions,
  Divider,
  Flex,
  Input,
  Modal,
  Row,
  Segmented,
  Space,
  Statistic,
  Tabs,
  Tag,
  Typography,
} from "antd";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import type { OpeningContent } from "typespec/common/openings";
import type { PaginationKey } from "typespec/common/pagination";
import {
  ApproveOpenings,
  holds,
  ManageOpenings,
  ManageProviders,
} from "typespec/orgs/authorization/types";
import type {
  OpeningRequestKind,
  OpeningTeamUser,
} from "typespec/orgs/openings/types";
import { isDefiniteRefusal } from "../api/client";
import { paths } from "../app/paths";
import { problemMessage } from "../components/common/APIErrorAlert";
import { useMyInfoQuery } from "../features/account/queries";
import { ApplicantsTab } from "../features/applications/ApplicantsTab";
import { useCanActOnApplications } from "../features/applications/access";
import { CandidatesTab } from "../features/applications/CandidatesTab";
import { listParams } from "../features/applications/listState";
import { activeStates } from "../features/applications/presentation";
import { OpeningProvidersTab } from "../features/marketplace/OpeningProvidersTab";
import {
  OpeningsBreadcrumb,
  openingTitle,
} from "../features/openings/OpeningsBreadcrumb";
import {
  openingPresentation,
  openingStateColors,
} from "../features/openings/presentation";
import { openingProblem } from "../features/openings/problems";
import {
  publicationFieldLabels,
  publicationGaps,
} from "../features/openings/publication";
import {
  useDecideOpeningRequestMutation,
  useDiscardOpeningMutation,
  useDiscardOpeningWorkingCopyMutation,
  useDuplicateOpeningMutation,
  useOpeningHistoryQuery,
  useOpeningQuery,
  useOpeningTags,
  useRequestOpeningChangeMutation,
  useWithdrawOpeningRequestMutation,
} from "../features/openings/queries";
import { PipelineTab } from "../features/pipelines/PipelineTab";
import { useStageCountsQuery } from "../features/pipelines/queries";

const overviewTab = "overview";
const pipelineTab = "pipeline";
const applicantsTab = "applicants";
const candidatesTab = "candidates";
const providersTab = "providers";

interface PageError {
  title: ReactNode;
  /** The publication fields to list. */
  fields?: readonly string[];
}

function ItemList({ items }: { items: readonly string[] }) {
  return (
    <ul>
      {items.map((item) => (
        <li key={item}>{item}</li>
      ))}
    </ul>
  );
}

function ErrorAlert({
  error,
  onClose,
}: {
  error: PageError;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  return (
    <Alert
      type="error"
      title={error.title}
      description={
        error.fields && (
          <ItemList items={publicationFieldLabels(t, error.fields)} />
        )
      }
      closable
      onClose={onClose}
    />
  );
}

type OpeningAction =
  | { kind: "request"; requestKind: OpeningRequestKind }
  | { kind: "approve" | "reject" };

export function OpeningDetailPage() {
  const { number: numberText } = useParams();
  const number = Number(numberText);
  const { t, i18n } = useTranslation();
  const { message, modal } = App.useApp();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const { dateTime: formatDateTime, date: formatDate } = useDateTimeFormat();
  const [pageKeys, setPageKeys] = useState<Array<PaginationKey | undefined>>([
    undefined,
  ]);
  const [pageIndex, setPageIndex] = useState(0);
  const [error, setError] = useState<PageError>();
  const [action, setAction] = useState<OpeningAction>();
  const [actionNote, setActionNote] = useState("");
  const [markNotProgressing, setMarkNotProgressing] = useState(true);
  const { data: me } = useMyInfoQuery();
  const query = useOpeningQuery(number);
  const counts = useStageCountsQuery(number);
  const history = useOpeningHistoryQuery({
    opening_number: number,
    limit: 25,
    ...(pageKeys[pageIndex] ? { pagination_key: pageKeys[pageIndex] } : {}),
  });
  const duplicate = useDuplicateOpeningMutation();
  const discardWorking = useDiscardOpeningWorkingCopyMutation();
  const discard = useDiscardOpeningMutation();
  const requestChange = useRequestOpeningChangeMutation();
  const decide = useDecideOpeningRequestMutation();
  const withdraw = useWithdrawOpeningRequestMutation();
  const duplicateKey = useIdempotencyKey(`opening-duplicate:${number}`);
  const discardWorkingKey = useIdempotencyKey(
    `opening-discard-working:${number}`,
  );
  const discardKey = useIdempotencyKey(`opening-discard:${number}`);
  const requestKey = useIdempotencyKey(`opening-request:${number}`);
  const decideKey = useIdempotencyKey(`opening-decide:${number}`);
  const withdrawKey = useIdempotencyKey(`opening-withdraw:${number}`);
  const opening = query.data;
  const canAct = useCanActOnApplications(opening);
  const canManage = me !== undefined && holds(me.permissions, ManageOpenings);
  const canManageProviders =
    me !== undefined && holds(me.permissions, ManageProviders);
  const canApprove = me !== undefined && holds(me.permissions, ApproveOpenings);
  const actionBusy =
    requestChange.isPending || decide.isPending || withdraw.isPending;
  const editable =
    canManage &&
    opening !== undefined &&
    ["draft", "published", "paused"].includes(opening.state) &&
    !["publish", "revise"].includes(opening.pending_request?.kind ?? "");
  const discardable = opening?.pending_request === undefined;
  const teamEditable =
    canManage &&
    opening !== undefined &&
    ["draft", "published", "paused"].includes(opening.state);
  const tags = useOpeningTags().catalog;
  const presentation = openingPresentation(t, i18n.language, tags);
  const [contentView, setContentView] = useState<"live" | "working">("working");
  const publicURL =
    me && opening
      ? `https://vetchium.com/org/${encodeURIComponent(me.org.domain.domain)}/openings/${opening.opening_number}`
      : undefined;

  const report = (cause: unknown, rotate: () => void) => {
    const problem = openingProblem(cause);
    if (problem.kind === "version-conflict") {
      void query.refetch();
      setError({ title: localized("openings.errors.versionConflict") });
    } else if (problem.kind === "quota-exceeded") {
      setError({
        title: localized((t) =>
          t("openings.errors.quota", {
            quota: problem.quota,
            count: problem.count,
          }),
        ),
      });
    } else if (problem.kind === "incomplete") {
      setError({
        title: localized("openings.errors.incomplete"),
        fields: problem.fields,
      });
    } else if (problem.kind === "hiring-team-invalid") {
      setError({
        title: localized((t) =>
          t("openings.errors.invalidTeam", {
            addresses: problem.emailAddresses.join(", "),
          }),
        ),
      });
    } else {
      setError({ title: localized((t) => problemMessage(t, cause)) });
    }
    if (isDefiniteRefusal(cause)) rotate();
  };
  const doDuplicate = async () => {
    if (!opening) return;
    try {
      const created = await duplicate.mutateAsync({
        request: { opening_number: number },
        key: duplicateKey.current(),
      });
      duplicateKey.rotate();
      navigate(paths.openingDetail(created.opening_number));
    } catch (cause) {
      report(cause, duplicateKey.rotate);
    }
  };
  const doDiscardWorking = async () => {
    if (!opening) return;
    try {
      await discardWorking.mutateAsync({
        request: { opening_number: number, version: opening.version },
        key: discardWorkingKey.current(),
      });
      discardWorkingKey.rotate();
      void message.success(t("openings.discardedWorking"));
    } catch (cause) {
      report(cause, discardWorkingKey.rotate);
    }
  };
  const doDiscard = async () => {
    if (!opening) return;
    try {
      await discard.mutateAsync({
        request: { opening_number: number, version: opening.version },
        key: discardKey.current(),
      });
      discardKey.rotate();
      void message.success(t("openings.discardedDraft"));
    } catch (cause) {
      report(cause, discardKey.rotate);
    }
  };
  const confirmDiscard = (working: boolean) =>
    modal.confirm({
      title: t(
        working
          ? "openings.confirmDiscardWorking"
          : "openings.confirmDiscardDraft",
      ),
      okText: t(working ? "openings.discardWorking" : "openings.discardDraft"),
      okButtonProps: { danger: true },
      cancelText: t("common.cancel"),
      onOk: () => (working ? doDiscardWorking() : doDiscard()),
    });
  const requestKinds: OpeningRequestKind[] =
    opening?.state === "draft"
      ? ["publish"]
      : opening?.state === "published"
        ? [
            ...(opening.working_content ? ["revise" as const] : []),
            "pause",
            "close",
          ]
        : opening?.state === "paused"
          ? [
              ...(opening.working_content ? ["revise" as const] : []),
              "reopen",
              "close",
            ]
          : [];
  const availableKinds = opening?.pending_request
    ? canApprove && ["published", "paused"].includes(opening.state)
      ? (["close"] as OpeningRequestKind[])
      : []
    : requestKinds;
  const missingForPublication =
    opening && canManage && opening.pending_request === undefined
      ? publicationFieldLabels(t, publicationGaps(opening))
      : [];
  const stateCount = (state: string) =>
    counts.data?.states.find((entry) => entry.state === state)?.count ?? 0;
  const applicantCount = stateCount("submitted");
  const candidateCount = activeStates.reduce(
    (sum, state) => sum + stateCount(state),
    0,
  );
  const openApplications = applicantCount + candidateCount;
  const positions = (opening?.live_content ?? opening?.working_content)
    ?.positions;
  const openAction = (next: OpeningAction) => {
    setAction(next);
    setActionNote("");
    setMarkNotProgressing(true);
    setError(undefined);
  };
  const submitAction = async () => {
    if (!opening || !action || actionBusy) return;
    const note = actionNote.trim();
    if (
      [...note].length > 2000 ||
      (action.kind === "reject" && note.length === 0)
    )
      return;
    try {
      if (action.kind === "request") {
        await requestChange.mutateAsync({
          request: {
            opening_number: number,
            version: opening.version,
            kind: action.requestKind,
            ...(note && { note }),
            ...(action.requestKind === "close" &&
              openApplications > 0 && {
                mark_applications_not_progressing: markNotProgressing,
              }),
          },
          key: requestKey.current(),
        });
        requestKey.rotate();
      } else {
        await decide.mutateAsync({
          request: {
            opening_number: number,
            version: opening.version,
            decision: action.kind,
            ...(note && { note }),
          },
          key: decideKey.current(),
        });
        decideKey.rotate();
      }
      setAction(undefined);
      void message.success(t("openings.actions.saved"));
    } catch (cause) {
      report(
        cause,
        action.kind === "request" ? requestKey.rotate : decideKey.rotate,
      );
    }
  };
  const doWithdraw = async () => {
    if (!opening || actionBusy) return;
    try {
      await withdraw.mutateAsync({
        request: { opening_number: number, version: opening.version },
        key: withdrawKey.current(),
      });
      withdrawKey.rotate();
      void message.success(t("openings.actions.withdrawn"));
    } catch (cause) {
      report(cause, withdrawKey.rotate);
    }
  };
  const teamUser = (member: OpeningTeamUser | undefined) =>
    member ? (
      <>
        {member.email}
        {!member.active && (
          <Tag color="warning">{t("openings.disabledMember")}</Tag>
        )}
      </>
    ) : (
      t("openings.notSet")
    );

  if (!Number.isInteger(number) || number <= 0)
    return <Alert type="error" title={t("openings.notFound")} />;
  if (query.isLoading)
    return <Typography.Text>{t("common.loading")}</Typography.Text>;
  if (query.isError || !opening)
    return (
      <Alert
        type="error"
        title={t("openings.notFound")}
        action={
          <Button onClick={() => void query.refetch()}>
            {t("common.retry")}
          </Button>
        }
      />
    );
  const live = opening.live_content;
  const working = opening.working_content;
  const shownContent: OpeningContent | undefined =
    live && working
      ? contentView === "live"
        ? live
        : working
      : (working ?? live);
  const changedFields =
    live && working
      ? publicationFieldLabels(
          t,
          (
            [
              ...new Set([...Object.keys(live), ...Object.keys(working)]),
            ] as Array<keyof OpeningContent>
          )
            .filter(
              (field) =>
                JSON.stringify(live[field]) !== JSON.stringify(working[field]),
            )
            .map((field) => `content.${field}`),
        )
      : [];
  const isLive = ["published", "paused"].includes(opening.state);
  const blocksRequest = (kind: OpeningRequestKind) =>
    (kind === "publish" || kind === "revise") &&
    missingForPublication.length > 0;
  const primaryKinds: readonly OpeningRequestKind[] = [
    "publish",
    "revise",
    "reopen",
  ];
  const sidePanel = (
    <Card title={t("openings.actions.title")}>
      <Flex vertical gap="middle">
        <Descriptions
          size="small"
          column={1}
          items={[
            {
              key: "state",
              label: t("openings.fields.state"),
              children: (
                <Tag color={openingStateColors[opening.state]}>
                  {t(`openings.states.${opening.state}`, {
                    defaultValue: opening.state,
                  })}
                </Tag>
              ),
            },
            ...(opening.revision > 0
              ? [
                  {
                    key: "revision",
                    label: t("openings.revision"),
                    children: opening.revision,
                  },
                ]
              : []),
          ]}
        />
        {opening.pending_request && (
          <Alert
            type="warning"
            showIcon
            icon={<ClockCircleOutlined aria-hidden />}
            title={t("openings.pendingRequestTitle", {
              kind: t(`openings.requestKinds.${opening.pending_request.kind}`, {
                defaultValue: opening.pending_request.kind,
              }),
            })}
            description={
              <Descriptions
                size="small"
                column={1}
                layout="vertical"
                items={[
                  {
                    key: "requester",
                    label: t("openings.actions.requester"),
                    children: opening.pending_request.requested_by_email,
                  },
                  {
                    key: "time",
                    label: t("openings.actions.requestedAt"),
                    children: formatDateTime(
                      opening.pending_request.requested_at,
                    ),
                  },
                  ...(opening.pending_request.note
                    ? [
                        {
                          key: "note",
                          label: t("openings.actions.note"),
                          children: opening.pending_request.note,
                        },
                      ]
                    : []),
                  ...(opening.pending_request.kind === "close" &&
                  opening.pending_request.mark_applications_not_progressing !==
                    undefined
                    ? [
                        {
                          key: "applications",
                          label: t("openings.actions.openApplications"),
                          children: t(
                            opening.pending_request
                              .mark_applications_not_progressing
                              ? "openings.actions.applicationsMarked"
                              : "openings.actions.applicationsKept",
                          ),
                        },
                      ]
                    : []),
                ]}
              />
            }
          />
        )}
        {missingForPublication.length > 0 && (
          <Alert
            type="warning"
            showIcon
            title={t("openings.publicationMissing")}
            description={
              <Flex vertical gap="small">
                <ItemList items={missingForPublication} />
                {editable && (
                  <Link to={paths.openingEdit(number)}>
                    {t("openings.completeInEditor")}
                  </Link>
                )}
              </Flex>
            }
          />
        )}
        {(canManage || canApprove) && (
          <Flex vertical gap="small">
            {opening.pending_request && canApprove && (
              <>
                <Button
                  type="primary"
                  block
                  onClick={() => openAction({ kind: "approve" })}
                  disabled={actionBusy}
                >
                  {t("openings.actions.approve")}
                </Button>
                <Button
                  danger
                  block
                  onClick={() => openAction({ kind: "reject" })}
                  disabled={actionBusy}
                >
                  {t("openings.actions.reject")}
                </Button>
              </>
            )}
            {canManage &&
              availableKinds.map((kind) => (
                <Button
                  key={kind}
                  block
                  type={
                    primaryKinds.includes(kind) && !opening.pending_request
                      ? "primary"
                      : "default"
                  }
                  danger={kind === "close"}
                  onClick={() =>
                    openAction({ kind: "request", requestKind: kind })
                  }
                  disabled={actionBusy || blocksRequest(kind)}
                >
                  {canApprove
                    ? t(`openings.actions.effects.${kind}`)
                    : t("openings.actions.submitForApproval", {
                        action: t(`openings.actions.effects.${kind}`),
                      })}
                </Button>
              ))}
            {opening.pending_request && canManage && (
              <Button
                block
                onClick={() => void doWithdraw()}
                loading={withdraw.isPending}
                disabled={actionBusy}
              >
                {t("openings.actions.withdraw")}
              </Button>
            )}
            {availableKinds.some(blocksRequest) && (
              <Typography.Text type="secondary">
                {t("openings.publishBlocked")}
              </Typography.Text>
            )}
          </Flex>
        )}
        {isLive && publicURL && (
          <>
            <Divider />
            <Flex vertical gap="small">
              <Typography.Text strong>
                {t("openings.publicURL")}
              </Typography.Text>
              <Typography.Text copyable={{ text: publicURL }} ellipsis>
                {publicURL}
              </Typography.Text>
              <Button
                onClick={() =>
                  void navigator.clipboard
                    .writeText(publicURL)
                    .then(() => message.success(t("openings.copied")))
                    .catch(() => message.error(t("openings.copyFailed")))
                }
              >
                {t("openings.copyURL")}
              </Button>
            </Flex>
          </>
        )}
      </Flex>
    </Card>
  );
  const overview = (
    <Row gutter={[24, 24]}>
      <Col xs={24} lg={16}>
        <Flex vertical gap="large">
          {shownContent && (
            <Flex vertical gap="middle">
              {live && working && (
                <Flex gap="middle" align="center" wrap>
                  <Segmented<"live" | "working">
                    value={contentView}
                    onChange={setContentView}
                    options={[
                      { value: "working", label: t("openings.workingContent") },
                      { value: "live", label: t("openings.liveContent") },
                    ]}
                  />
                  <Typography.Text type="secondary">
                    {changedFields.length > 0
                      ? t("openings.changedFields", {
                          fields: changedFields.join(", "),
                        })
                      : t("openings.noChangedFields")}
                  </Typography.Text>
                </Flex>
              )}
              <OpeningView
                content={shownContent}
                presentation={presentation}
                titleLevel={2}
              />
            </Flex>
          )}
          <Card
            title={t("openings.editor.team")}
            extra={
              teamEditable && (
                <Link to={paths.openingEdit(number)}>
                  {t("openings.editTeam")}
                </Link>
              )
            }
          >
            <Descriptions
              column={1}
              items={[
                {
                  key: "manager",
                  label: t("openings.fields.hiringManager"),
                  children: teamUser(opening.hiring_manager),
                },
                {
                  key: "recruiter",
                  label: t("openings.editor.recruiter"),
                  children: teamUser(opening.recruiter),
                },
                {
                  key: "members",
                  label: t("openings.editor.teamMembers"),
                  children: opening.team_members.length ? (
                    <Space wrap>
                      {opening.team_members.map((member) => (
                        <span key={member.email}>{teamUser(member)}</span>
                      ))}
                    </Space>
                  ) : (
                    t("openings.notSet")
                  ),
                },
                {
                  key: "notes",
                  label: t("openings.editor.internalNotes"),
                  children: opening.internal_notes ?? t("openings.notSet"),
                },
              ]}
            />
          </Card>
          <Card title={t("openings.history")} loading={history.isLoading}>
            {history.isError && (
              <Alert
                type="error"
                title={t("common.loadError")}
                action={
                  <Button onClick={() => void history.refetch()}>
                    {t("common.retry")}
                  </Button>
                }
              />
            )}
            <ol>
              {history.data?.entries.map((entry) => (
                <li
                  key={`${entry.created_at}-${entry.version}-${entry.action}`}
                >
                  <Typography.Text>
                    {formatDateTime(entry.created_at)} ·{" "}
                    {t(`openings.historyActions.${entry.action}`, {
                      defaultValue: entry.action,
                    })}{" "}
                    ·{" "}
                    {entry.actor_email ??
                      t(`applications.history.actors.${entry.actor}`, {
                        defaultValue: entry.actor,
                      })}
                    {entry.request_kind
                      ? ` · ${t(`openings.requestKinds.${entry.request_kind}`, { defaultValue: entry.request_kind })}`
                      : ""}
                    {entry.request_state
                      ? ` · ${t(`openings.requestStates.${entry.request_state}`, { defaultValue: entry.request_state })}`
                      : ""}
                    {entry.request_note ? ` · ${entry.request_note}` : ""}
                    {entry.decision_note ? ` · ${entry.decision_note}` : ""}
                  </Typography.Text>
                </li>
              ))}
            </ol>
            <Flex justify="end" gap="small">
              <Button
                disabled={pageIndex === 0 || history.isFetching}
                onClick={() => setPageIndex(pageIndex - 1)}
              >
                {t("common.previous")}
              </Button>
              <Button
                disabled={
                  !history.data?.next_pagination_key || history.isFetching
                }
                onClick={() => {
                  const key = history.data?.next_pagination_key;
                  if (key) {
                    setPageKeys((old) => [...old.slice(0, pageIndex + 1), key]);
                    setPageIndex(pageIndex + 1);
                  }
                }}
              >
                {t("common.next")}
              </Button>
            </Flex>
          </Card>
        </Flex>
      </Col>
      <Col xs={24} lg={8}>
        <SidePanel>{sidePanel}</SidePanel>
      </Col>
    </Row>
  );
  // Later tasks add their tabs here, each shown only to who may use it.
  const countedLabel = (text: string, count: number) => (
    <span>
      {text} <Badge count={count} showZero color="blue" size="small" />
    </span>
  );
  const tabs: Array<{ key: string; label: ReactNode; children: ReactNode }> = [
    {
      key: overviewTab,
      label: t("openings.tabs.overview"),
      children: overview,
    },
    ...(counts.data
      ? [
          {
            key: applicantsTab,
            label: countedLabel(t("openings.tabs.applicants"), applicantCount),
            children: (
              <Card>
                <ApplicantsTab
                  key={number}
                  openingNumber={number}
                  canAct={canAct}
                  stages={counts.data.stages.map((entry) => entry.stage)}
                  questions={opening.live_content?.questions ?? []}
                />
              </Card>
            ),
          },
          {
            key: candidatesTab,
            label: countedLabel(t("openings.tabs.candidates"), candidateCount),
            children: (
              <Card>
                <CandidatesTab
                  key={number}
                  openingNumber={number}
                  counts={counts.data}
                  questions={opening.live_content?.questions ?? []}
                />
              </Card>
            ),
          },
        ]
      : []),
    ...(canManage
      ? [
          {
            key: pipelineTab,
            label: t("openings.tabs.pipeline"),
            children: (
              <PipelineTab
                key={number}
                openingNumber={number}
                editable={teamEditable}
              />
            ),
          },
        ]
      : []),
    ...(canManageProviders
      ? [
          {
            key: providersTab,
            label: t("openings.tabs.providers"),
            children: (
              <OpeningProvidersTab
                key={number}
                openingNumber={number}
                canManage={teamEditable}
              />
            ),
          },
        ]
      : []),
  ];
  const requestedTab = searchParams.get("tab");
  const activeTab = tabs.some((tab) => tab.key === requestedTab)
    ? (requestedTab as string)
    : overviewTab;

  return (
    <Space orientation="vertical" size="large" className="full-width">
      <title>{t("openings.detailTitle", { number })}</title>
      <OpeningsBreadcrumb opening={opening} />
      <Flex justify="space-between" align="center" wrap gap="small">
        <Flex gap="small" align="center" wrap>
          <Typography.Title level={1}>
            {openingTitle(opening) ?? t("openings.untitled")}{" "}
            <Typography.Text type="secondary">#{number}</Typography.Text>
          </Typography.Title>
          <Tag color={openingStateColors[opening.state]}>
            {t(`openings.states.${opening.state}`, {
              defaultValue: opening.state,
            })}
          </Tag>
          {opening.pending_request && (
            <Tag color="gold" icon={<ClockCircleOutlined aria-hidden />}>
              {t("openings.pendingTag", {
                kind: t(
                  `openings.requestKinds.${opening.pending_request.kind}`,
                  {
                    defaultValue: opening.pending_request.kind,
                  },
                ),
              })}
            </Tag>
          )}
        </Flex>
        <Flex gap="small" wrap>
          {editable && (
            <Link to={paths.openingEdit(number)}>
              <Button icon={<EditOutlined />} aria-label={t("openings.edit")}>
                {t("openings.edit")}
              </Button>
            </Link>
          )}
          {canManage && opening.state !== "discarded" && (
            <Button
              icon={<CopyOutlined />}
              aria-label={t("openings.duplicate")}
              onClick={() => void doDuplicate()}
              loading={duplicate.isPending}
            >
              {t("openings.duplicate")}
            </Button>
          )}
          {editable && discardable && opening.state === "draft" && (
            <Button
              danger
              icon={<DeleteOutlined />}
              aria-label={t("openings.discardDraft")}
              onClick={() => confirmDiscard(false)}
            >
              {t("openings.discardDraft")}
            </Button>
          )}
          {editable &&
            opening.pending_request?.kind !== "revise" &&
            opening.state !== "draft" &&
            opening.working_content && (
              <Button danger onClick={() => confirmDiscard(true)}>
                {t("openings.discardWorking")}
              </Button>
            )}
        </Flex>
      </Flex>
      {error && action === undefined && (
        <ErrorAlert error={error} onClose={() => setError(undefined)} />
      )}
      {counts.data && !["draft", "discarded"].includes(opening.state) && (
        <Row gutter={[16, 16]} align="stretch">
          <Col xs={12} lg={6} style={{ display: "flex" }}>
            <Card className="full-width">
              <Statistic
                title={t("openings.stats.newApplicants")}
                value={applicantCount}
              />
            </Card>
          </Col>
          <Col xs={12} lg={6} style={{ display: "flex" }}>
            <Card className="full-width">
              <Statistic
                title={t("openings.stats.candidates")}
                value={candidateCount}
              />
            </Card>
          </Col>
          <Col xs={12} lg={6} style={{ display: "flex" }}>
            <Card className="full-width">
              <Statistic
                title={t("openings.stats.hired")}
                value={stateCount("joined")}
                suffix={
                  positions === undefined
                    ? undefined
                    : t("openings.stats.ofPositions", { count: positions })
                }
              />
              {positions !== undefined && (
                <Typography.Text type="secondary" style={{ display: "block" }}>
                  {t("openings.stats.positionsLabel", { count: positions })}
                </Typography.Text>
              )}
              {positions !== undefined && stateCount("joined") > positions && (
                <Typography.Text type="warning">
                  {t("openings.stats.overHired")}
                </Typography.Text>
              )}
            </Card>
          </Col>
          <Col xs={12} lg={6} style={{ display: "flex" }}>
            <Card className="full-width">
              <Statistic
                title={t("openings.expiresAt")}
                value={
                  opening.expires_at
                    ? formatDate(opening.expires_at)
                    : t("openings.notSet")
                }
                styles={{ content: { fontSize: 20 } }}
              />
            </Card>
          </Col>
        </Row>
      )}
      <Tabs
        activeKey={activeTab}
        onChange={(key) =>
          setSearchParams(
            (current) => {
              const next = new URLSearchParams(current);
              if (key === overviewTab) next.delete("tab");
              else next.set("tab", key);
              for (const name of listParams) next.delete(name);
              return next;
            },
            { replace: true },
          )
        }
        items={tabs}
      />
      <Modal
        title={
          action?.kind === "request"
            ? canApprove
              ? t(`openings.actions.effects.${action.requestKind}`)
              : t("openings.actions.submitForApproval", {
                  action: t(`openings.actions.effects.${action.requestKind}`),
                })
            : action
              ? t(`openings.actions.${action.kind}`)
              : undefined
        }
        open={action !== undefined}
        onCancel={() => {
          if (!actionBusy) setAction(undefined);
        }}
        onOk={() => void submitAction()}
        closable={!actionBusy}
        keyboard={!actionBusy}
        cancelButtonProps={{ disabled: actionBusy }}
        okText={
          action?.kind === "request" && !canApprove
            ? t("openings.actions.submit")
            : t("common.confirm")
        }
        okButtonProps={{
          disabled:
            (action?.kind === "reject" && !actionNote.trim()) ||
            [...actionNote.trim()].length > 2000,
          loading: actionBusy,
        }}
        destroyOnHidden
      >
        {error && (
          <ErrorAlert error={error} onClose={() => setError(undefined)} />
        )}
        {((action?.kind === "request" &&
          ["pause", "close"].includes(action.requestKind)) ||
          (action?.kind === "approve" &&
            ["pause", "close"].includes(
              opening.pending_request?.kind ?? "",
            ))) && (
          <Alert
            type="warning"
            title={t(
              `openings.actions.consequences.${action?.kind === "request" ? action.requestKind : opening.pending_request?.kind}`,
            )}
          />
        )}
        {action?.kind === "request" &&
          action.requestKind === "close" &&
          openApplications > 0 && (
            <Flex vertical gap="small" style={{ marginBottom: 16 }}>
              <Checkbox
                checked={markNotProgressing}
                disabled={actionBusy}
                onChange={(event) =>
                  setMarkNotProgressing(event.target.checked)
                }
              >
                {t("openings.actions.markNotProgressing", {
                  count: openApplications,
                  applicants: applicantCount,
                  candidates: candidateCount,
                })}
              </Checkbox>
              <Typography.Text type="secondary">
                {t("openings.actions.markNotProgressingHelp")}
              </Typography.Text>
            </Flex>
          )}
        {action?.kind === "approve" &&
          opening.pending_request?.kind === "close" &&
          opening.pending_request.mark_applications_not_progressing && (
            <Alert
              type="warning"
              showIcon
              style={{ marginBottom: 16 }}
              title={t("openings.actions.approveMarksApplications")}
            />
          )}
        <Typography.Paragraph>
          {t(
            action?.kind === "reject"
              ? "openings.actions.rejectNote"
              : "openings.actions.optionalNote",
          )}
        </Typography.Paragraph>
        <Input.TextArea
          aria-label={t("openings.actions.note")}
          value={actionNote}
          onChange={(event) => setActionNote(event.target.value)}
          disabled={actionBusy}
          rows={4}
        />
      </Modal>
    </Space>
  );
}
