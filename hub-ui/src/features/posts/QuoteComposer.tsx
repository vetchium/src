import { RetweetOutlined } from "@ant-design/icons";
import {
  App,
  Button,
  Flex,
  Form,
  Input,
  Modal,
  Tooltip,
  Typography,
} from "antd";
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

/**
 * The Quote button and its dialog. Every tier may quote (PST-QTE-001). The
 * form remounts on each open, so a closed dialog keeps no draft.
 */
export function QuoteButton({
  target,
  preview,
  title,
  iconOnly = false,
  disabledReason,
}: {
  target: QuoteTarget;
  /** What the quote points at, shown above the words. */
  preview: ReactNode;
  title: string;
  /** A re-share icon named for screen readers, for dense lists like the Timeline. */
  iconOnly?: boolean;
  /** Why quoting is not possible; the icon stays, disabled, with this tooltip. */
  disabledReason?: string;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <>
      {iconOnly ? (
        <Tooltip title={disabledReason ?? t("posts.quote.button")}>
          <span>
            <Button
              type="text"
              size="small"
              icon={<RetweetOutlined />}
              aria-label={t("posts.quote.button")}
              aria-haspopup="dialog"
              disabled={disabledReason !== undefined}
              onClick={() => setOpen(true)}
            />
          </span>
        </Tooltip>
      ) : (
        <Button size="small" onClick={() => setOpen(true)}>
          {t("posts.quote.button")}
        </Button>
      )}
      <Modal
        title={title}
        open={open}
        footer={null}
        destroyOnHidden
        onCancel={() => setOpen(false)}
      >
        <QuoteForm
          target={target}
          preview={preview}
          onDone={() => setOpen(false)}
        />
      </Modal>
    </>
  );
}
