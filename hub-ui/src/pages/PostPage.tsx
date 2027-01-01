import { useUnsavedChangesGuard } from "@vetchium/portal-ui/unsaved-changes";
import {
  Alert,
  Breadcrumb,
  Button,
  Card,
  Flex,
  Form,
  Input,
  Skeleton,
  Tabs,
  Typography,
} from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Link,
  Navigate,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router";
import {
  isBody,
  isPostID,
  MaxBodyLength,
  type Post,
} from "typespec/hub/posts/posts";
import type { Reply } from "typespec/hub/posts/replies";
import { isProfileAddress } from "typespec/hub/profile/public";
import { HubPostNotFoundError } from "typespec/problem/hub/posts";
import { isProblem } from "../api/client";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { NoIndex } from "../components/common/NoIndex";
import { PostNames } from "../features/posts/names";
import { PostCard } from "../features/posts/PostCard";
import { PostReplyComposer } from "../features/posts/PostReplyComposer";
import { PostTagsField } from "../features/posts/PostTagsField";
import { QuotesList } from "../features/posts/QuotesList";
import { useEditPostMutation, usePostQuery } from "../features/posts/queries";
import { replyContextOf } from "../features/posts/replyContext";
import { Thread } from "../features/posts/Thread";
import { useMyInfoQuery } from "../features/profile/queries";

function EditForm({ post, onDone }: { post: Post; onDone: () => void }) {
  const { t } = useTranslation();
  const edit = useEditPostMutation();
  // An Article has no body and is not edited here.
  const original = post.body ?? "";
  const [body, setBody] = useState(original);
  const [tags, setTags] = useState<string[]>(post.tags ?? []);
  const size = [...body].length;
  const savedTags = post.tags ?? [];
  useUnsavedChangesGuard(
    body !== original ||
      tags.length !== savedTags.length ||
      tags.some((tag, index) => tag !== savedTags[index]),
  );
  return (
    <Form
      layout="vertical"
      onFinish={() =>
        edit.mutate(
          { post_id: post.post_id, body, revision: post.revision, tags },
          { onSuccess: onDone },
        )
      }
    >
      <Flex vertical gap="small">
        <Form.Item
          label={t("posts.edit.label")}
          htmlFor="post-edit-body"
          style={{ marginBottom: 0 }}
        >
          <Input.TextArea
            id="post-edit-body"
            value={body}
            rows={4}
            onChange={(event) => setBody(event.target.value)}
          />
        </Form.Item>
        <Typography.Text type={size > MaxBodyLength ? "danger" : "secondary"}>
          {t("posts.composer.counter", { count: size, max: MaxBodyLength })}
        </Typography.Text>
        <PostTagsField
          id="post-edit-tags"
          value={tags}
          onChange={setTags}
          disabled={edit.isPending}
        />
        <Flex gap="small">
          <Button
            type="primary"
            htmlType="submit"
            loading={edit.isPending}
            disabled={!isBody(body.trim())}
          >
            {t("posts.edit.save")}
          </Button>
          <Button onClick={onDone}>{t("common.cancel")}</Button>
        </Flex>
        <APIErrorAlert error={edit.error} />
      </Flex>
    </Form>
  );
}

export function PostPage() {
  return (
    <>
      <NoIndex />
      <PostView />
    </>
  );
}

function NotFound() {
  const { t } = useTranslation();
  return (
    <Alert
      type="warning"
      showIcon
      title={t("posts.notFound.title")}
      description={t("posts.notFound.description")}
    />
  );
}

function PostView() {
  const { t } = useTranslation();
  const params = useParams();
  const address = (params.address ?? "").toLowerCase();
  const postID = params.postId ?? "";
  const replyID = params.replyId;
  const valid =
    isProfileAddress(address) &&
    isPostID(postID) &&
    (replyID === undefined || isPostID(replyID));
  const post = usePostQuery(address, postID, valid);
  const { data: me } = useMyInfoQuery();
  const navigate = useNavigate();
  const [editing, setEditing] = useState(false);
  const [composed, setComposed] = useState<Reply[]>([]);
  const [search, setSearch] = useSearchParams();
  const tab = search.get("tab") === "quotes" ? "quotes" : "replies";
  if (!valid) return <NotFound />;
  if (post.isPending) return <Skeleton active />;
  if (post.isError) {
    return isProblem(post.error, HubPostNotFoundError.type) ? (
      <NotFound />
    ) : (
      <APIErrorAlert error={post.error} />
    );
  }
  // An alias in the URL redirects to the permanent handle (PST-UI-001).
  if (post.data.owner.handle !== address) {
    return (
      <Navigate
        replace
        to={`/u/${post.data.owner.handle}/posts/${post.data.post_id}${
          replyID === undefined ? "" : `/replies/${replyID}`
        }${tab === "quotes" ? "?tab=quotes" : ""}`}
      />
    );
  }
  return (
    <PostNames posts={[post.data]}>
      <Flex vertical gap="middle">
        <title>
          {t("posts.documentTitle", { name: post.data.owner.display_name })}
        </title>
        <Breadcrumb
          items={[
            {
              title: <Link to="/timeline">{t("navigation.timeline")}</Link>,
            },
            { title: t("posts.title") },
          ]}
        />
        {editing ? (
          <Card size="small">
            <EditForm post={post.data} onDone={() => setEditing(false)} />
          </Card>
        ) : (
          <PostCard
            post={post.data}
            link={false}
            onEdit={() => setEditing(true)}
            onRemoved={() =>
              void navigate(`/u/${post.data.owner.handle}`, { replace: true })
            }
          >
            <PostReplyComposer
              ctx={replyContextOf(post.data, me?.handle)}
              allowReplies={post.data.allow_replies}
              ownerName={post.data.owner.display_name}
              onPosted={(reply) => setComposed((now) => [...now, reply])}
            />
          </PostCard>
        )}
        <Tabs
          activeKey={tab}
          onChange={(key) =>
            setSearch(key === "quotes" ? { tab: key } : {}, { replace: true })
          }
          items={[
            {
              key: "replies",
              label: t("posts.repliesTab", { count: post.data.reply_count }),
              children: (
                <Thread
                  post={post.data}
                  viewer={me?.handle}
                  focusID={replyID}
                  posted={composed.filter(
                    (reply) => reply.post_id === post.data.post_id,
                  )}
                />
              ),
            },
            {
              key: "quotes",
              label: t("posts.quotesTab", { count: post.data.quote_count }),
              children: <QuotesList target={post.data} />,
            },
          ]}
        />
      </Flex>
    </PostNames>
  );
}
