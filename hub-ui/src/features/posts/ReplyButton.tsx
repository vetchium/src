import { CommentOutlined } from "@ant-design/icons";
import { Button, Flex, Form, Input, Modal, Tooltip, Typography } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isBody, MaxBodyLength, type Post } from "typespec/hub/posts/posts";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { useReplyMutation } from "./queries";

function ReplyForm({ post, onDone }: { post: Post; onDone: () => void }) {
  const { t } = useTranslation();
  const reply = useReplyMutation();
  const [body, setBody] = useState("");
  const size = [...body].length;
  return (
    <Form
      layout="vertical"
      onFinish={() =>
        reply.mutate(
          { owner: post.owner.handle, post_id: post.post_id, body },
          { onSuccess: onDone },
        )
      }
    >
      <Flex vertical gap="small">
        <Form.Item
          label={t("posts.reply.label")}
          htmlFor="timeline-reply-body"
          style={{ marginBottom: 0 }}
        >
          <Input.TextArea
            id="timeline-reply-body"
            autoFocus
            value={body}
            rows={3}
            onChange={(event) => setBody(event.target.value)}
            aria-describedby="timeline-reply-counter"
          />
        </Form.Item>
        <Typography.Text
          id="timeline-reply-counter"
          type={size > MaxBodyLength ? "danger" : "secondary"}
        >
          {t("posts.composer.counter", { count: size, max: MaxBodyLength })}
        </Typography.Text>
        <APIErrorAlert error={reply.error} />
        <Flex gap="small" justify="end">
          <Button onClick={onDone}>{t("common.cancel")}</Button>
          <Button
            type="primary"
            htmlType="submit"
            loading={reply.isPending}
            disabled={!isBody(body.trim())}
          >
            {t("posts.thread.submit")}
          </Button>
        </Flex>
      </Flex>
    </Form>
  );
}

/**
 * The reply icon of a post card and the dialog it opens, so the words stay the
 * focus instead of a text link. The form remounts on each open.
 */
export function ReplyButton({
  post,
  disabledReason,
}: {
  post: Post;
  /** Why replying is not possible; the icon stays, disabled, with this tooltip. */
  disabledReason?: string;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const label = t("posts.reply.button");
  return (
    <>
      <Tooltip title={disabledReason ?? label}>
        <span>
          <Button
            type="text"
            size="small"
            icon={<CommentOutlined />}
            aria-label={label}
            aria-haspopup="dialog"
            disabled={disabledReason !== undefined}
            onClick={() => setOpen(true)}
          />
        </span>
      </Tooltip>
      <Modal
        title={t("posts.reply.title", { handle: post.owner.handle })}
        open={open}
        footer={null}
        destroyOnHidden
        onCancel={() => setOpen(false)}
      >
        <ReplyForm post={post} onDone={() => setOpen(false)} />
      </Modal>
    </>
  );
}
