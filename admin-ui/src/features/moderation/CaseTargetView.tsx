import { ArticleMarkdown, useImageRenewal } from "@vetchium/portal-ui/articles";
import { useDateTimeFormat } from "@vetchium/portal-ui/date-time";
import { OpeningTagList } from "@vetchium/portal-ui/opening-tags";
import { OpeningView } from "@vetchium/portal-ui/openings";
import { Alert, Avatar, Card, Descriptions, Flex, Typography } from "antd";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import type { GetModerationCaseResponse } from "typespec/admin/moderation/moderation";
import type { OpeningContent } from "typespec/common/openings";
import { openingPresentation } from "./openingPresentation";

/** An Opening as the Hub shows it, with its links inactive (MOD-UI-008). */
function CaseOpening({ content }: { content: OpeningContent }) {
  const { t, i18n } = useTranslation();
  const presentation = useMemo(
    () => openingPresentation(t, i18n.language),
    [t, i18n.language],
  );
  return (
    <OpeningView
      content={content}
      presentation={presentation}
      titleLevel={2}
      linksInactive
    />
  );
}

/** The reported words as they are now, or the account (MOD-CAS-004). */
export function CaseTargetView({
  value,
  onImageError,
}: {
  value: GetModerationCaseResponse;
  onImageError: () => void;
}) {
  const { t } = useTranslation();
  const { dateTime } = useDateTimeFormat();
  const renewImages = useImageRenewal(onImageError);
  const articleLabels = useMemo(
    () => ({
      footnotes: t("moderation.article.footnotes"),
      footnoteBack: (reference: number) =>
        t("moderation.article.footnoteBack", { reference }),
      taskDone: t("moderation.article.taskDone"),
      taskOpen: t("moderation.article.taskOpen"),
      imageDeleted: t("moderation.article.imageDeleted"),
      diagram: t("moderation.article.diagram"),
    }),
    [t],
  );
  const { content, account } = value;
  if (account) {
    return (
      <Card>
        <Flex vertical gap="middle">
          <Flex gap="middle" align="center">
            <Avatar
              shape={value.target_type === "org" ? "square" : "circle"}
              size={56}
              src={account.picture_url}
              alt=""
            >
              {account.display_name.slice(0, 1)}
            </Avatar>
            <Typography.Title level={3} style={{ margin: 0, minWidth: 0 }}>
              {account.display_name}
            </Typography.Title>
          </Flex>
          <Descriptions
            size="small"
            column={1}
            items={[
              account.handle
                ? {
                    key: "handle",
                    label: t("moderation.case.handle"),
                    children: `@${account.handle}`,
                  }
                : {
                    key: "domain",
                    label: t("moderation.case.domain"),
                    children: account.domain,
                  },
              {
                key: "state",
                label: t("moderation.case.accountState"),
                children: t(`moderation.accountStates.${account.state}`, {
                  defaultValue: account.state,
                }),
              },
              {
                key: "plan",
                label: t("moderation.case.plan"),
                children: account.plan,
              },
            ]}
          />
        </Flex>
      </Card>
    );
  }

  // An account that no longer exists has neither.
  if (!content) return null;
  if (content.words_removed || value.status === "deleted") {
    return (
      <Alert
        type="info"
        showIcon
        title={t(
          content.words_removed
            ? "moderation.case.wordsRemoved"
            : "moderation.case.deleted",
        )}
      />
    );
  }
  if (content.opening) return <CaseOpening content={content.opening} />;
  return (
    <Card>
      <Flex vertical gap="small">
        {content.created_at && (
          <Typography.Text type="secondary">
            {t("moderation.case.created", {
              date: dateTime(content.created_at),
            })}
          </Typography.Text>
        )}
        {content.title && (
          <Typography.Title level={2} style={{ margin: 0 }}>
            {content.title}
          </Typography.Title>
        )}
        <OpeningTagList
          tags={content.tags ?? []}
          name={(oid) => oid}
          label={t("moderation.opening.tags")}
        />
        {value.target_type === "article" ? (
          <ArticleMarkdown
            source={content.body ?? ""}
            images={content.images}
            idPrefix={value.case_id}
            labels={articleLabels}
            linksInactive
            onImageError={renewImages}
          />
        ) : (
          <Typography.Paragraph
            style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}
          >
            {content.body}
          </Typography.Paragraph>
        )}
      </Flex>
    </Card>
  );
}
