import {
  OpeningTagList,
  openingTagName,
} from "@vetchium/portal-ui/opening-tags";
import { useTranslation } from "react-i18next";
import type { OpeningTagOID } from "typespec/common/opening_tags";
import { useOpeningTags } from "../openings/queries";

/** The tags of a post, each by name and icon; not links (PST-TAG-005). */
export function PostTags({ tags }: { tags: OpeningTagOID[] | undefined }) {
  const { t, i18n } = useTranslation();
  const catalog = useOpeningTags();
  if (tags === undefined || tags.length === 0) return null;
  return (
    <OpeningTagList
      tags={tags}
      name={(oid) => openingTagName(catalog.catalog, oid, i18n.language)}
      label={t("posts.tags.aria")}
    />
  );
}
