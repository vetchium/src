import {
  type ArticleMarkdownProps,
  ArticleMarkdown as SharedArticleMarkdown,
} from "@vetchium/portal-ui/articles";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";

export function ArticleMarkdown(
  props: Omit<ArticleMarkdownProps, "labels" | "linksInactive">,
) {
  const { t } = useTranslation();
  const labels = useMemo(
    () => ({
      footnotes: t("articles.footnotes"),
      footnoteBack: (reference: number) =>
        t("articles.footnoteBack", { reference }),
      taskDone: t("articles.taskDone"),
      taskOpen: t("articles.taskOpen"),
      imageDeleted: t("articles.imageDeleted"),
      diagram: t("articles.diagram"),
    }),
    [t],
  );
  return <SharedArticleMarkdown {...props} labels={labels} />;
}
