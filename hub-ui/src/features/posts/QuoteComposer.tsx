import { App, Button, Flex, Form, Input, Modal, Typography } from "antd";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { isBody, MaxBodyLength } from "typespec/hub/posts/posts";
import type { QuoteTarget } from "typespec/hub/posts/quotes";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { AllowRepliesSwitch } from "./PostComposer";
import { PostTagsField } from "./PostTagsField";
import { useCreateQuoteMutation } from "./queries";

function QuoteForm({
  target,
  preview,
  onDone,
}: {
  target: QuoteTarget;
  preview: ReactNode;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const navigate = useNavigate();
  const create = useCreateQuoteMutation();
  const [body, setBody] = useState("");
  const [tags, setTags] = useState<string[]>([]);
  const [allowReplies, setAllowReplies] = useState(true);
  const size = [...body].length;
  const submit = () =>
    create.mutate(
      {
        target,
        body,
        allow_replies: allowReplies,
        tags,
      },
      {
        onSuccess: (post) => {
          void message.success(t("posts.quote.done"));
          onDone();
          void navigate(`/u/${post.owner.handle}/posts/${post.post_id}`);
        },
      },
    );
  return (
    <Form layout="vertical" onFinish={submit}>
      <Flex vertical gap="small">
        <Form.Item
          label={t("posts.quote.label")}
          htmlFor="quote-body"
          style={{ marginBottom: 0 }}
        >
          <Input.TextArea
            id="quote-body"
            autoFocus
            value={body}
            rows={4}
            onChange={(event) => setBody(event.target.value)}
            aria-describedby="quote-counter"
          />
        </Form.Item>
        <Typography.Text
          id="quote-counter"
          type={size > MaxBodyLength ? "danger" : "secondary"}
        >
          {t("posts.composer.counter", { count: size, max: MaxBodyLength })}
        </Typography.Text>
        {preview}
        <PostTagsField
          id="quote-tags"
          value={tags}
          onChange={setTags}
          disabled={create.isPending}
        />
        <Flex gap="middle" wrap align="end">
          <AllowRepliesSwitch
            id="quote-allow-replies"
            checked={allowReplies}
            onChange={setAllowReplies}
            disabled={create.isPending}
          />
        </Flex>
        <APIErrorAlert error={create.error} />
        <Flex gap="small" justify="end">
          <Button onClick={onDone}>{t("common.cancel")}</Button>
          <Button
            type="primary"
            htmlType="submit"
            loading={create.isPending}
            disabled={!isBody(body.trim())}
          >
            {t("posts.quote.submit")}
          </Button>
        </Flex>
      </Flex>
    </Form>
  );
}

/** The quote dialog, controlled by its caller. The form remounts on each open. */
export function QuoteDialog({
  target,
  preview,
  title,
  open,
  onClose,
}: {
  target: QuoteTarget;
  /** What the quote points at, shown above the words. */
  preview: ReactNode;
  title: string;
  open: boolean;
  onClose: () => void;
}) {
  return (
    <Modal
      title={title}
      open={open}
      footer={null}
      destroyOnHidden
      onCancel={onClose}
    >
      <QuoteForm target={target} preview={preview} onDone={onClose} />
    </Modal>
  );
}

/**
 * The Quote button and its dialog. Every tier may quote (PST-QTE-001). A
 * closed dialog keeps no draft.
 */
export function QuoteButton({
  target,
  preview,
  title,
}: {
  target: QuoteTarget;
  preview: ReactNode;
  title: string;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="small" onClick={() => setOpen(true)}>
        {t("posts.quote.button")}
      </Button>
      <QuoteDialog
        target={target}
        preview={preview}
        title={title}
        open={open}
        onClose={() => setOpen(false)}
      />
    </>
  );
}
