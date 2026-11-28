import { OpeningTagSelect } from "@vetchium/portal-ui/opening-tags";
import { Form } from "antd";
import { useTranslation } from "react-i18next";
import { maxPostTags } from "typespec/hub/posts/posts";
import { useOpeningTags } from "../openings/queries";

/** Picks at most three catalog tags for a post or quote (PST-UI-006). */
export function PostTagsField({
  id,
  value,
  onChange,
  disabled,
}: {
  id: string;
  value: string[];
  onChange: (value: string[]) => void;
  disabled?: boolean;
}) {
  const { t, i18n } = useTranslation();
  const tags = useOpeningTags();
  return (
    <Form.Item
      label={t("posts.tags.label")}
      htmlFor={id}
      extra={t("posts.tags.optional", { max: maxPostTags })}
      style={{ marginBottom: 0 }}
    >
      <OpeningTagSelect
        id={id}
        value={value}
        onChange={onChange}
        locale={i18n.language}
        catalog={tags.catalog}
        maxCount={maxPostTags}
        unavailable={tags.failed ? t("posts.tags.unavailable") : undefined}
        placeholder={t("posts.tags.placeholder")}
        disabled={disabled}
      />
    </Form.Item>
  );
}
