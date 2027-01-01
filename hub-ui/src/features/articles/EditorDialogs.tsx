import { useMutation } from "@tanstack/react-query";
import { Alert, App, Button, Checkbox, Flex, Form, Input, Modal } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  isSlug,
  MaxSlugLength,
  normalizeSlug,
  suggestSlug,
} from "typespec/hub/articles/articles";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";

/** The dialog's write did not run: the text before it could not be saved. */
export class NotSaved extends Error {}

function WriteError({ error }: { error: unknown }) {
  const { t } = useTranslation();
  if (!error) return null;
  return error instanceof NotSaved ? (
    <Alert type="error" showIcon title={t("articles.editor.notSavedFirst")} />
  ) : (
    <APIErrorAlert error={error} />
  );
}

export interface SlugChoice {
  slug: string;
  allowReplies: boolean;
}

/** Publishes, or with `publish` false changes the address alone
 * (ART-UI-006, ART-UI-007). It is mounted only while open. */
export function SlugDialog({
  publish,
  firstPublish,
  published,
  currentSlug,
  title,
  handle,
  write,
  onClose,
}: {
  publish: boolean;
  firstPublish: boolean;
  published: boolean;
  currentSlug?: string;
  title: string;
  handle: string;
  write: (choice: SlugChoice) => Promise<void>;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [value, setValue] = useState(
    () => currentSlug ?? suggestSlug(title.trim()),
  );
  const [allowReplies, setAllowReplies] = useState(true);
  const slug = normalizeSlug(value.trim());
  const valid = isSlug(slug);
  const save = useMutation({ mutationFn: write, onSuccess: onClose });
  const submit = () => {
    if (valid && !save.isPending) save.mutate({ slug, allowReplies });
  };
  return (
    <Modal
      open
      title={t(
        publish ? "articles.editor.publishTitle" : "articles.editor.slugTitle",
      )}
      okText={t(
        publish ? "articles.editor.publish" : "articles.editor.saveAddress",
      )}
      cancelText={t("common.cancel")}
      confirmLoading={save.isPending}
      okButtonProps={{ disabled: !valid }}
      onOk={submit}
      onCancel={onClose}
    >
      <Flex vertical gap="middle">
        <Form layout="vertical" component="div">
          <Form.Item
            label={t("articles.editor.address")}
            htmlFor="article-slug"
            style={{ marginBottom: 0 }}
            validateStatus={value !== "" && !valid ? "error" : undefined}
            help={
              value !== "" && !valid
                ? t("articles.editor.addressRule", { max: MaxSlugLength })
                : undefined
            }
            extra={
              <span style={{ overflowWrap: "anywhere" }}>
                {window.location.origin}/u/{handle}/articles/{slug}
              </span>
            }
          >
            <Input
              id="article-slug"
              value={value}
              onChange={(event) => setValue(event.target.value)}
              onPressEnter={submit}
            />
          </Form.Item>
        </Form>
        {published && currentSlug !== undefined && slug !== currentSlug ? (
          <Alert
            type="warning"
            showIcon
            title={t("articles.editor.addressWarning")}
          />
        ) : null}
        {publish && firstPublish ? (
          <Checkbox
            checked={allowReplies}
            onChange={(event) => setAllowReplies(event.target.checked)}
          >
            {t("articles.editor.allowReplies")}
          </Checkbox>
        ) : null}
        <WriteError error={save.error} />
      </Flex>
    </Modal>
  );
}

/** Another writer changed the Article; nothing is overwritten until the author
 * chooses (ART-UI-004). */
export function ConflictDialog({
  open,
  myText,
  load,
}: {
  open: boolean;
  myText: () => string;
  load: () => Promise<void>;
}) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const newer = useMutation({ mutationFn: load });
  return (
    <Modal
      open={open}
      title={t("articles.editor.conflictTitle")}
      closable={false}
      keyboard={false}
      mask={{ closable: false }}
      footer={
        <Flex wrap justify="end" gap="small">
          <Button
            onClick={() =>
              void navigator.clipboard
                .writeText(myText())
                .then(() => message.success(t("articles.editor.copied")))
            }
          >
            {t("articles.editor.copyMine")}
          </Button>
          <Button
            type="primary"
            loading={newer.isPending}
            onClick={() => newer.mutate()}
          >
            {t("articles.editor.loadNewer")}
          </Button>
        </Flex>
      }
    >
      <Flex vertical gap="middle">
        {t("articles.editor.conflictContent")}
        <WriteError error={newer.error} />
      </Flex>
    </Modal>
  );
}
