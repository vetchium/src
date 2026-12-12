import { Alert, Button, Flex, Form, Input, Typography } from "antd";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isBody, MaxBodyLength } from "typespec/hub/posts/posts";
import type { Reply } from "typespec/hub/posts/replies";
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
  initialBody = "",
  autoFocus = false,
  onLeaveEmpty,
  onPosted,
  onDone,
}: {
  ctx: ReplyContext;
  /** Unique on the page: the field and the counter take it. */
  id: string;
  parentReplyID?: string;
  replyToReplyID?: string;
  /** Who the reply answers (PST-UI-025, PST-UI-027); it names the field. */
  context: string;
  initialBody?: string;
  autoFocus?: boolean;
  /** Called when focus leaves the form while the field is empty. */
  onLeaveEmpty?: () => void;
  /** Called with each reply the form posts. */
  onPosted?: (posted: Reply) => void;
  /** Called with the posted reply, and without one on Cancel; Cancel shows
   * only with it. */
  onDone?: (posted?: Reply) => void;
}) {
  const { t } = useTranslation();
  const reply = useReplyMutation();
  const [body, setBody] = useState(initialBody);
  const placed = useRef(false);
  const size = [...body].length;
  return (
    <Form
      layout="vertical"
      onBlur={(event) => {
        if (
          onLeaveEmpty &&
          body.trim() === "" &&
          !event.currentTarget.contains(event.relatedTarget)
        ) {
          onLeaveEmpty();
        }
      }}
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
            onSuccess: (posted) => {
              setBody("");
              onPosted?.(posted);
              onDone?.(posted);
            },
          },
        )
      }
    >
      <Flex vertical gap="small">
        <Typography.Text strong>{context}</Typography.Text>
        <Form.Item htmlFor={id} style={{ marginBottom: 0 }}>
          <Input.TextArea
            id={id}
            autoFocus={autoFocus}
            value={body}
            rows={3}
            aria-label={context}
            aria-describedby={`${id}-counter`}
            onChange={(event) => setBody(event.target.value)}
            onFocus={(event) => {
              // Typing goes on after a seeded first letter; only the first
              // focus places the caret.
              if (autoFocus && !placed.current) {
                placed.current = true;
                const end = event.target.value.length;
                event.target.setSelectionRange(end, end);
              }
            }}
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
            <Button onClick={() => onDone()}>{t("common.cancel")}</Button>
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
