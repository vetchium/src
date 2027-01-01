import { useQuery } from "@tanstack/react-query";
import { useDateTimeFormat } from "@vetchium/portal-ui/date-time";
import { Button, Drawer, Flex, Spin, Typography } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { ArticleVersion } from "typespec/hub/articles/articles";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { ArticleMarkdown } from "./ArticleMarkdown";
import { articleVersionQuery, articleVersionsQuery } from "./queries";

/** The kept versions; one opens rendered, with Restore (ART-UI-010). */
export function VersionsDrawer({
  articleID,
  latestVersion,
  onRestore,
  onClose,
}: {
  articleID: string;
  latestVersion: number;
  /** Absent when the author's plan cannot write. */
  onRestore?: (version: ArticleVersion) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const format = useDateTimeFormat();
  const [chosen, setChosen] = useState<number>();
  const versions = useQuery(articleVersionsQuery(articleID, latestVersion));
  const version = useQuery({
    ...articleVersionQuery(articleID, chosen ?? 0),
    enabled: chosen !== undefined,
  });
  return (
    <Drawer
      open
      size="large"
      title={
        chosen === undefined
          ? t("articles.editor.versions")
          : t("articles.editor.versionTitle", { number: chosen })
      }
      onClose={onClose}
      extra={
        chosen === undefined ? null : (
          <Button onClick={() => setChosen(undefined)}>
            {t("articles.editor.allVersions")}
          </Button>
        )
      }
    >
      {chosen === undefined ? (
        <Flex vertical gap="middle">
          {versions.isPending ? <Spin /> : null}
          {versions.isError ? <APIErrorAlert error={versions.error} /> : null}
          {versions.data?.versions.map((item) => (
            <Flex key={item.version} vertical align="start">
              <Button
                type="link"
                style={{ padding: 0, height: "auto", whiteSpace: "normal" }}
                onClick={() => setChosen(item.version)}
              >
                {t("articles.editor.versionItem", {
                  number: item.version,
                  title: item.title || t("articles.untitled"),
                })}
              </Button>
              <Typography.Text type="secondary">
                {format.dateTime(item.created_at)}
              </Typography.Text>
            </Flex>
          ))}
        </Flex>
      ) : (
        <Flex vertical gap="middle">
          {version.isPending ? <Spin /> : null}
          {version.isError ? <APIErrorAlert error={version.error} /> : null}
          {version.data ? (
            <>
              {onRestore ? (
                <div>
                  <Button
                    type="primary"
                    onClick={() => onRestore(version.data)}
                  >
                    {t("articles.editor.restore")}
                  </Button>
                </div>
              ) : null}
              <Typography.Title level={2} style={{ margin: 0 }}>
                {version.data.title || t("articles.untitled")}
              </Typography.Title>
              <ArticleMarkdown
                source={version.data.body}
                images={version.data.images}
                idPrefix={`version-${chosen}-`}
              />
            </>
          ) : null}
        </Flex>
      )}
    </Drawer>
  );
}
