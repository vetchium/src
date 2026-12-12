import { Alert, Button, Flex, Form, Input, Typography } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isBody, MaxBodyLength } from "typespec/hub/posts/posts";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { OperationStillPendingError } from "../applications/actions";
import { useReplyMutation } from "./queries";
import type { ReplyContext } from "./replyContext";

/**
 * The one reply form: under the post, under a reply or sub-reply, and in a
 * post card's reply box. `parentReplyID` makes a sub-reply and
 * `replyToReplyID` names the sub-reply it answers (PST-RPL-017).
 */
export function ReplyForm({
  ctx,
  id,
  parentReplyID,
  replyToReplyID,
  context,
  autoFocus = false,
  onDone,
}: {
  ctx: ReplyContext;
  /** Unique on the page: the field and the counter take it. */
  id: string;
  parentReplyID?: string;
  replyToReplyID?: string;
  /** Who the reply answers (PST-UI-025). Without it the field has a label. */
  context?: string;
  autoFocus?: boolean;
  /** Called after a reply posts and on Cancel; Cancel shows only with it. */
  onDone?: (posted: boolean) => void;
}) {
  const { t } = useTranslation();
  const reply = useReplyMutation();
  const [body, setBody] = useState("");
  const size = [...body].length;
  const label = t("posts.thread.composerLabel");
  return (
    <Form
      layout="vertical"
      onFinish={() =>
        reply.mutate(
          {
            owner: ctx.owner,
            post_id: ctx.postID,
            ...(parentReplyID !== undefined && {
              parent_reply_id: parentReplyID,
            }),
            ...(replyToReplyID !== undefined && {
              reply_to_reply_id: replyToReplyID,
            }),
            body,
          },
          {
            onSuccess: () => {
              setBody("");
              onDone?.(true);
            },
          },
        )
      }
    >
      <Flex vertical gap="small">
        {context !== undefined ? (
          <Typography.Text strong>{context}</Typography.Text>
        ) : null}
        <Form.Item
          label={context === undefined ? label : undefined}
          htmlFor={id}
          style={{ marginBottom: 0 }}
        >
          <Input.TextArea
            id={id}
            autoFocus={autoFocus}
            value={body}
            rows={3}
            aria-label={context ?? label}
            aria-describedby={`${id}-counter`}
            onChange={(event) => setBody(event.target.value)}
          />
        </Form.Item>
        <Typography.Text
          id={`${id}-counter`}
          type={size > MaxBodyLength ? "danger" : "secondary"}
        >
          {t("posts.composer.counter", { count: size, max: MaxBodyLength })}
        </Typography.Text>
        <Flex gap="small">
          <Button
            type="primary"
            htmlType="submit"
            loading={reply.isPending}
            disabled={!isBody(body.trim())}
          >
            {t("posts.thread.submit")}
          </Button>
          {onDone ? (
            <Button onClick={() => onDone(false)}>{t("common.cancel")}</Button>
          ) : null}
        </Flex>
        {reply.error instanceof OperationStillPendingError ? (
          <Alert type="info" showIcon title={t("posts.thread.stillPending")} />
        ) : (
          <APIErrorAlert error={reply.error} />
        )}
      </Flex>
    </Form>
  );
}
