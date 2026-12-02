import { PlusOutlined } from "@ant-design/icons";
import { Button, Flex, Form, Input, Modal, Switch, Typography } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isBody, MaxBodyLength } from "typespec/hub/posts/posts";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { PostTagsField } from "./PostTagsField";
import { useCreatePostMutation } from "./queries";

/** The switch of a composer and the quote dialog (PST-UI-006). */
export function AllowRepliesSwitch({
  id,
  checked,
  onChange,
  disabled,
}: {
  id: string;
  checked: boolean;
  onChange: (value: boolean) => void;
  disabled?: boolean;
}) {
  const { t } = useTranslation();
  return (
    <Form.Item
      label={t("posts.allowReplies.label")}
      htmlFor={id}
      style={{ marginBottom: 0 }}
    >
      <Switch
        id={id}
        checked={checked}
        onChange={onChange}
        disabled={disabled}
      />
    </Form.Item>
  );
}

function PostForm({ onDone }: { onDone: () => void }) {
  const { t } = useTranslation();
  const create = useCreatePostMutation();
  const [body, setBody] = useState("");
  const [tags, setTags] = useState<string[]>([]);
  const [allowReplies, setAllowReplies] = useState(true);
  const size = [...body].length;
  const valid = isBody(body.trim());
  const submit = () =>
    create.mutate(
      { body, allow_replies: allowReplies, tags },
      {
        onSuccess: () => {
          onDone();
        },
      },
    );
  return (
    <Form layout="vertical" onFinish={submit}>
      <Flex vertical gap="small">
        <Form.Item
          label={t("posts.composer.label")}
          htmlFor="post-body"
          style={{ marginBottom: 0 }}
        >
          <Input.TextArea
            id="post-body"
            autoFocus
            value={body}
            rows={4}
            onChange={(event) => setBody(event.target.value)}
            aria-describedby="post-counter"
          />
        </Form.Item>
        <Typography.Text
          id="post-counter"
          type={size > MaxBodyLength ? "danger" : "secondary"}
        >
          {t("posts.composer.counter", { count: size, max: MaxBodyLength })}
        </Typography.Text>
        <PostTagsField
          id="post-tags"
          value={tags}
          onChange={setTags}
          disabled={create.isPending}
        />
        <Flex gap="middle" wrap align="end">
          <AllowRepliesSwitch
            id="post-allow-replies"
            checked={allowReplies}
            onChange={setAllowReplies}
            disabled={create.isPending}
          />
          <Button onClick={onDone}>{t("common.cancel")}</Button>
          <Button
            type="primary"
            htmlType="submit"
            loading={create.isPending}
            disabled={!valid}
          >
            {t("posts.composer.submit")}
          </Button>
        </Flex>
        <APIErrorAlert error={create.error} />
      </Flex>
    </Form>
  );
}

/**
 * Creates a top-level post (PST-POS-001, PST-POS-004). A one-line prompt opens
 * the composer in a dialog; the form remounts on each open, so a closed dialog
 * keeps no draft, and closing returns focus to the prompt.
 */
export function PostComposer() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Flex gap="small" align="center">
        <Input.TextArea
          readOnly
          autoSize={{ minRows: 1, maxRows: 1 }}
          placeholder={t("posts.composer.placeholder")}
          aria-label={t("posts.composer.open")}
          aria-haspopup="dialog"
          style={{ flex: 1, cursor: "pointer" }}
          onClick={() => setOpen(true)}
          onKeyDown={(event) => {
            if (event.key === "Enter" || event.key === " ") {
              event.preventDefault();
              setOpen(true);
            }
          }}
        />
        <Button
          type="primary"
          shape="circle"
          icon={<PlusOutlined />}
          aria-label={t("posts.composer.open")}
          aria-haspopup="dialog"
          onClick={() => setOpen(true)}
        />
      </Flex>
      <Modal
        title={t("posts.composer.label")}
        open={open}
        footer={null}
        destroyOnHidden
        onCancel={() => setOpen(false)}
      >
        <PostForm onDone={() => setOpen(false)} />
      </Modal>
    </>
  );
}
