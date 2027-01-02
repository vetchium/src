import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { APIError, getProblemType } from "@vetchium/portal-ui/api";
import { useImageRenewal } from "@vetchium/portal-ui/articles";
import { useDateTimeFormat } from "@vetchium/portal-ui/date-time";
import { SidePanel } from "@vetchium/portal-ui/shell";
import { useUnsavedChangesGuard } from "@vetchium/portal-ui/unsaved-changes";
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  Flex,
  Form,
  Grid,
  Input,
  Row,
  Segmented,
  Tag,
  Typography,
  theme,
} from "antd";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import {
  ArticleImageIDs,
  type ArticleStatus,
  type ArticleVersion,
  isBody,
  isImageContentType,
  isTitle,
  MaxBodyLength,
  MaxImageBytes,
  MaxImages,
  MaxTitleLength,
  type MyArticle,
} from "typespec/hub/articles/articles";
import type { ArticleImage } from "typespec/hub/posts/article_card";
import { HubArticleConflictError } from "typespec/problem/hub/articles";
import { useActionKey } from "../../api/actionKey";
import { hubAPI } from "../../api/hub";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { ModerationLabel } from "../moderation/ModerationLabel";
import { PostTagsField } from "../posts/PostTagsField";
import { ArticleMarkdown } from "./ArticleMarkdown";
import {
  Autosaver,
  type AutosaveSnapshot,
  type StoredCopy,
  sameCopy,
  type WorkingCopy,
} from "./autosave";
import { ConflictDialog, NotSaved, SlugDialog } from "./EditorDialogs";
import { MarkdownToolbar } from "./MarkdownToolbar";
import { type MarkdownAction, markdownEdit } from "./markdownEdit";
import { articlePath } from "./paths";
import { articleVersionQuery, refreshArticleReaders } from "./queries";
import { replaceIn, typeInto } from "./textarea";
import { VersionsDrawer } from "./VersionsDrawer";

// A limit shows once this share of it is used (ART-UI-009).
const nearLimit = 0.9;
const areaHeight = "60vh";

function storedCopy(article: MyArticle): StoredCopy {
  return {
    title: article.title,
    body: article.body,
    tags: article.tags ?? [],
    revision: article.revision,
  };
}

function invalidPart(copy: WorkingCopy): string | undefined {
  if (!isTitle(copy.title.trim())) return "title";
  if (!isBody(copy.body)) return "body";
  if (ArticleImageIDs(copy.body).length > MaxImages) return "images";
  return undefined;
}

function withImages(
  known: ArticleImage[],
  more: ArticleImage[],
): ArticleImage[] {
  const ids = new Set(more.map((image) => image.image_id));
  return [...known.filter((image) => !ids.has(image.image_id)), ...more];
}

/** The editor of one Article (ART-UI-002 to ART-UI-011). The text field is
 * uncontrolled, so that typing in a long text renders nothing. */
export function ArticleEditor({
  article,
  entitled,
  handle,
}: {
  article: MyArticle;
  /** The author's plan can write Articles. */
  entitled: boolean;
  handle: string;
}) {
  const { t } = useTranslation();
  const { message, modal } = App.useApp();
  const { token } = theme.useToken();
  const wide = Grid.useBreakpoint().lg === true;
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const withKey = useActionKey();
  const id = article.article_id;
  // A hidden Article takes no write but its removal (MOD-PST-007).
  const hidden = article.moderation !== undefined;
  const writable = entitled && !hidden;

  const [status, setStatus] = useState<ArticleStatus>(article);
  const [title, setTitle] = useState(article.title);
  const [tags, setTags] = useState<string[]>(article.tags ?? []);
  // The text as the preview and the counts show it, some time behind typing.
  const [text, setText] = useState(article.body);
  const [images, setImages] = useState(article.images);
  const [generation, setGeneration] = useState(0);
  const [mode, setMode] = useState<"write" | "preview">("write");
  const [dialog, setDialog] = useState<"publish" | "slug" | "versions">();
  const [uploading, setUploading] = useState(0);
  const [actionError, setActionError] = useState<unknown>();
  const area = useRef<HTMLTextAreaElement>(null);
  const textTimer = useRef<number>(undefined);
  const uploads = useRef(0);
  const askedImages = useRef(new Set<string>());
  const deleted = useRef(false);

  const [autosaver] = useState(
    () =>
      new Autosaver<ArticleStatus>(
        storedCopy(article),
        Date.parse(article.updated_at),
        {
          save: (copy) => hubAPI.autosaveArticle({ article_id: id, ...copy }),
          read: async () =>
            storedCopy(await hubAPI.getMyArticle({ article_id: id })),
          classify: (error) => {
            if (getProblemType(error) === HubArticleConflictError.type) {
              return "conflict";
            }
            return error instanceof APIError && error.status < 500
              ? "refused"
              : "lost";
          },
          invalid: invalidPart,
          saved: setStatus,
          now: () => Date.now(),
          schedule: (run, delay) => {
            const timer = window.setTimeout(run, delay);
            return () => window.clearTimeout(timer);
          },
        },
      ),
  );
  const saving = useSyncExternalStore(
    autosaver.subscribe,
    autosaver.getSnapshot,
  );
  useEffect(() => {
    autosaver.resume();
    return () => autosaver.pause();
  }, [autosaver]);
  useUnsavedChangesGuard(
    useCallback(
      () => !deleted.current && (uploads.current > 0 || autosaver.unsaved()),
      [autosaver],
    ),
  );

  const showText = (value: string) => {
    window.clearTimeout(textTimer.current);
    textTimer.current = window.setTimeout(
      () => setText(value),
      // Rendering a long text takes long enough to wait for a real pause.
      value.length > 20_000 ? 1_500 : 400,
    );
  };
  useEffect(() => () => window.clearTimeout(textTimer.current), []);

  const load = (copy: WorkingCopy, more: ArticleImage[]) => {
    window.clearTimeout(textTimer.current);
    setImages((known) => withImages(known, more));
    setTitle(copy.title);
    setTags(copy.tags);
    setText(copy.body);
    setGeneration((current) => current + 1);
  };

  // A text can name an image that this page has not seen, such as one pasted
  // from another Article.
  useEffect(() => {
    if (status.revision === article.revision) return;
    const unknown = ArticleImageIDs(autosaver.current.body).filter(
      (imageID) =>
        !askedImages.current.has(imageID) &&
        !images.some((image) => image.image_id === imageID),
    );
    if (unknown.length === 0) return;
    for (const imageID of unknown) askedImages.current.add(imageID);
    void hubAPI
      .getMyArticle({ article_id: id })
      .then((read) => setImages((known) => withImages(known, read.images)));
  }, [status.revision, article.revision, autosaver, images, id]);

  const renewImages = useImageRenewal(() => {
    void hubAPI
      .getMyArticle({ article_id: id })
      .then((read) => setImages((known) => withImages(known, read.images)));
  });

  const latest = useQuery({
    ...articleVersionQuery(id, status.latest_version),
    enabled: status.latest_version > 0,
  });
  // The working copy holds something that the newest version does not.
  const differs =
    latest.data !== undefined &&
    !sameCopy(
      { ...latest.data, tags: latest.data.tags ?? [] },
      { title, body: text, tags },
    );
  const published = status.state === "published";
  const readers = () =>
    published ? refreshArticleReaders(queryClient) : Promise.resolve();

  const failed = (error: unknown) => {
    if (error instanceof NotSaved) return;
    if (getProblemType(error) === HubArticleConflictError.type) {
      autosaver.conflict();
      return;
    }
    setActionError(error);
  };
  const settle = async () => {
    const revision = await autosaver.settle();
    if (revision === undefined) throw new NotSaved();
    return revision;
  };

  /** A write that names a revision. An autosave sent while it runs would
   * make that revision stale and look like another writer. */
  const atRevision = async <Result,>(
    write: (revision: number) => Promise<Result>,
  ) => {
    const revision = await settle();
    autosaver.pause();
    try {
      return await write(revision);
    } finally {
      autosaver.resume();
    }
  };

  const saveVersion = useMutation({
    mutationFn: () => {
      setActionError(undefined);
      return atRevision((revision) =>
        withKey(`version:${revision}`, (key) =>
          hubAPI.saveArticleVersion({ article_id: id, revision }, key),
        ),
      );
    },
    onSuccess: async (next) => {
      setStatus(next);
      void message.success(
        t("articles.editor.versionSaved", { number: next.latest_version }),
      );
      await readers();
    },
    onError: failed,
  });

  const writeSlug = async (slug: string) => {
    if (slug === status.slug) return;
    setStatus(await hubAPI.setArticleSlug({ article_id: id, slug }));
    await readers();
  };
  const publish = async (slug: string, allowReplies: boolean) => {
    setActionError(undefined);
    await atRevision(async (revision) => {
      await writeSlug(slug);
      try {
        setStatus(
          await hubAPI.publishArticle({
            article_id: id,
            revision,
            allow_replies:
              status.first_published_at === undefined
                ? allowReplies
                : undefined,
          }),
        );
      } catch (error) {
        if (getProblemType(error) === HubArticleConflictError.type) {
          setDialog(undefined);
          autosaver.conflict();
        }
        throw error;
      }
    });
    void message.success(t("articles.editor.published"));
    await refreshArticleReaders(queryClient);
  };

  const unpublish = () =>
    modal.confirm({
      title: t("articles.unpublishTitle"),
      content: t("articles.unpublishContent"),
      okText: t("articles.unpublish"),
      cancelText: t("common.cancel"),
      onOk: async () => {
        setActionError(undefined);
        try {
          await hubAPI.unpublishArticle({ article_id: id });
          setStatus(await hubAPI.getMyArticle({ article_id: id }));
          await refreshArticleReaders(queryClient);
          void message.success(t("articles.unpublishDone"));
        } catch (error) {
          failed(error);
        }
      },
    });

  const remove = () =>
    modal.confirm({
      title: t("articles.editor.deleteTitle"),
      content: t("articles.editor.deleteContent"),
      okText: t("articles.editor.delete"),
      okButtonProps: { danger: true },
      cancelText: t("common.cancel"),
      onOk: async () => {
        setActionError(undefined);
        autosaver.pause();
        try {
          await hubAPI.deleteArticle({ article_id: id });
        } catch (error) {
          autosaver.resume();
          failed(error);
          return;
        }
        deleted.current = true;
        await refreshArticleReaders(queryClient);
        void message.success(t("articles.editor.deleted"));
        await navigate("/articles");
      },
    });

  /** Puts a version's text in the working copy (ART-VER-005). */
  const take = (version: ArticleVersion) => {
    const copy = {
      title: version.title,
      body: version.body,
      tags: version.tags ?? [],
    };
    autosaver.edit(copy);
    load(copy, version.images);
    setDialog(undefined);
    void autosaver.settle();
  };
  const restore = (version: ArticleVersion) => {
    const now = autosaver.current;
    const inNoVersion =
      latest.data !== undefined &&
      !sameCopy({ ...latest.data, tags: latest.data.tags ?? [] }, now);
    if (!inNoVersion) {
      take(version);
      return;
    }
    modal.confirm({
      title: t("articles.editor.restoreTitle"),
      content: t("articles.editor.restoreContent"),
      okText: t("articles.editor.restore"),
      cancelText: t("common.cancel"),
      onOk: () => take(version),
    });
  };
  const discard = () => {
    const version = latest.data;
    if (!version) return;
    modal.confirm({
      title: t("articles.editor.discardTitle"),
      content: t("articles.editor.discardContent"),
      okText: t("articles.editor.discard"),
      okButtonProps: { danger: true },
      cancelText: t("common.cancel"),
      onOk: () => take(version),
    });
  };

  const edit = (action: MarkdownAction) => {
    const field = area.current;
    if (!field) return;
    typeInto(
      field,
      markdownEdit(
        action,
        field.value,
        field.selectionStart,
        field.selectionEnd,
      ),
    );
  };

  /** Puts `next` where the placeholder of an upload is, if it is still
   * there, without taking the author away from what they type. */
  const replacePlaceholder = (placeholder: string, next: string) => {
    const field = area.current;
    const from = field?.value.indexOf(placeholder) ?? -1;
    if (!field || from < 0) return;
    const to = from + placeholder.length;
    const { selectionStart: start, selectionEnd: end } = field;
    const moved = (position: number) =>
      position >= to ? position + next.length - placeholder.length : position;
    // The caret that did not move goes where the description is written.
    const waiting = start === to && end === to;
    const change = {
      from,
      to,
      text: next,
      selectStart: waiting ? from + Math.min(2, next.length) : moved(start),
      selectEnd: waiting ? from + Math.min(2, next.length) : moved(end),
    };
    if (document.activeElement === field) typeInto(field, change);
    else replaceIn(field, change);
  };

  const upload = async (file: File) => {
    const field = area.current;
    if (!field) return;
    const type = file.type;
    if (!isImageContentType(type)) {
      void message.error(t("articles.editor.imageType"));
      return;
    }
    if (file.size > MaxImageBytes) {
      void message.error(t("errors.articleImageTooLarge"));
      return;
    }
    const used = ArticleImageIDs(autosaver.current.body).length;
    if (used + uploads.current >= MaxImages) {
      void message.error(t("articles.editor.imageLimit", { limit: MaxImages }));
      return;
    }
    uploads.current += 1;
    setUploading(uploads.current);
    setActionError(undefined);
    const placeholder = `![${t("articles.editor.uploading")}](uploading:${crypto.randomUUID().slice(0, 8)})`;
    const at = field.selectionEnd;
    typeInto(field, {
      from: field.selectionStart,
      to: at,
      text: placeholder,
      selectStart: field.selectionStart + placeholder.length,
      selectEnd: field.selectionStart + placeholder.length,
    });
    try {
      const image = await withKey(
        `image:${file.name}:${file.size}:${file.lastModified}`,
        (key) => hubAPI.uploadArticleImage(file, type, key),
      );
      setImages((known) => withImages(known, [image]));
      replacePlaceholder(placeholder, `![](article-image:${image.image_id})`);
      void message.success(t("articles.editor.imageAdded"));
    } catch (error) {
      replacePlaceholder(placeholder, "");
      setActionError(error);
    } finally {
      uploads.current -= 1;
      setUploading(uploads.current);
    }
  };
  const addImages = (files: File[]) => {
    for (const file of files) void upload(file);
  };

  const titleLength = [...title].length;
  const textLength = [...text].length;
  const imageCount = ArticleImageIDs(text).length;
  const writing = wide || mode === "write";
  const busy = uploading > 0;
  const saveState = (
    <SaveStatus snapshot={saving} onRetry={() => void autosaver.retry()} />
  );

  return (
    <Flex vertical gap="middle">
      <Typography.Title level={1} style={{ margin: 0 }}>
        {t(
          writable
            ? "articles.editor.heading"
            : "articles.editor.headingReadOnly",
        )}
      </Typography.Title>
      {article.moderation ? (
        <ModerationLabel
          reasonCode={article.moderation.reason_code}
          authorText={article.moderation.author_text}
        />
      ) : null}
      {entitled ? null : (
        <Alert
          type="info"
          showIcon
          title={t("articles.upgrade.title")}
          description={
            <Flex vertical align="start">
              {t("articles.upgrade.readOnly")}
              <Link to="/plan">{t("articles.upgrade.link")}</Link>
            </Flex>
          }
        />
      )}
      {published && differs ? (
        <Alert
          type="warning"
          showIcon
          title={t("articles.editor.readersSeeSaved")}
          action={
            writable ? (
              <Button size="small" onClick={discard}>
                {t("articles.editor.discard")}
              </Button>
            ) : null
          }
        />
      ) : null}
      <Row gutter={[16, 16]}>
        <Col xs={24} lg={16}>
          <Flex vertical gap="small">
            {wide ? null : saveState}
            <label htmlFor="article-title">{t("articles.editor.title")}</label>
            <Input
              id="article-title"
              size="large"
              readOnly={!writable}
              value={title}
              status={titleLength > MaxTitleLength ? "error" : undefined}
              onChange={(event) => {
                setTitle(event.target.value);
                autosaver.edit({ title: event.target.value });
              }}
            />
            {titleLength > MaxTitleLength * nearLimit ? (
              <Count used={titleLength} limit={MaxTitleLength} />
            ) : null}
            <label htmlFor="article-text">{t("articles.editor.text")}</label>
            {wide ? null : (
              <Segmented
                block
                value={mode}
                onChange={setMode}
                options={[
                  { value: "write", label: t("articles.editor.write") },
                  { value: "preview", label: t("articles.editor.preview") },
                ]}
              />
            )}
            {writable && writing ? (
              <MarkdownToolbar onAction={edit} onImages={addImages} />
            ) : null}
            <Row gutter={[12, 12]}>
              <Col xs={24} lg={12} style={writing ? {} : { display: "none" }}>
                <textarea
                  key={generation}
                  ref={area}
                  id="article-text"
                  className="article-source"
                  readOnly={!writable}
                  defaultValue={autosaver.current.body}
                  style={{
                    height: areaHeight,
                    background: token.colorBgContainer,
                    borderColor: token.colorBorder,
                    borderRadius: token.borderRadius,
                    color: token.colorText,
                    fontFamily: token.fontFamilyCode,
                  }}
                  onInput={(event) => {
                    const value = event.currentTarget.value;
                    autosaver.edit({ body: value });
                    showText(value);
                  }}
                  onPaste={(event) => {
                    const files = [...event.clipboardData.files];
                    if (!writable || files.length === 0) return;
                    event.preventDefault();
                    addImages(files);
                  }}
                  onDragOver={(event) => {
                    if (event.dataTransfer.types.includes("Files")) {
                      event.preventDefault();
                    }
                  }}
                  onDrop={(event) => {
                    const files = [...event.dataTransfer.files];
                    if (files.length === 0) return;
                    event.preventDefault();
                    if (writable) addImages(files);
                  }}
                />
              </Col>
              {wide || mode === "preview" ? (
                <Col xs={24} lg={12}>
                  <section
                    aria-label={t("articles.editor.preview")}
                    className="article-preview"
                    style={{
                      height: areaHeight,
                      borderColor: token.colorBorderSecondary,
                      borderRadius: token.borderRadius,
                    }}
                  >
                    <ArticleMarkdown
                      source={text}
                      images={images}
                      idPrefix="preview-"
                      onImageError={renewImages}
                    />
                  </section>
                </Col>
              ) : null}
            </Row>
            <Flex wrap gap="middle">
              {imageCount > 0 ? (
                <Typography.Text type="secondary">
                  {t("articles.editor.imageCount", {
                    used: imageCount,
                    limit: MaxImages,
                  })}
                </Typography.Text>
              ) : null}
              {textLength > MaxBodyLength * nearLimit ? (
                <Count used={textLength} limit={MaxBodyLength} />
              ) : null}
            </Flex>
          </Flex>
        </Col>
        <Col xs={24} lg={8}>
          <SidePanel>
            <Card>
              <Flex vertical gap="middle">
                <div>
                  <Tag color={published ? "success" : "default"}>
                    {t(`articles.state.${status.state}`)}
                  </Tag>
                </div>
                {wide ? saveState : null}
                {actionError ? <APIErrorAlert error={actionError} /> : null}
                {busy ? (
                  <Typography.Text type="secondary">
                    {t("articles.editor.waitForUpload")}
                  </Typography.Text>
                ) : null}
                {writable ? (
                  <Flex vertical gap="small">
                    {published ? null : (
                      <Button
                        type="primary"
                        disabled={busy}
                        onClick={() => setDialog("publish")}
                      >
                        {t("articles.editor.publish")}
                      </Button>
                    )}
                    <Button
                      type={published ? "primary" : "default"}
                      disabled={busy}
                      loading={saveVersion.isPending}
                      onClick={() => saveVersion.mutate()}
                    >
                      {t(
                        published
                          ? "articles.editor.saveVersionAndUpdate"
                          : "articles.editor.saveVersion",
                      )}
                    </Button>
                  </Flex>
                ) : null}
                {published ? (
                  <Flex vertical gap="small">
                    {status.slug ? (
                      <Link to={articlePath(handle, status.slug)}>
                        {t("articles.editor.view")}
                      </Link>
                    ) : null}
                    {hidden ? null : (
                      <Button onClick={unpublish}>
                        {t("articles.unpublish")}
                      </Button>
                    )}
                  </Flex>
                ) : null}
                <div>
                  <Typography.Text strong>
                    {t("articles.editor.address")}
                  </Typography.Text>
                  <Typography.Paragraph
                    type={status.slug ? undefined : "secondary"}
                    style={{ marginBottom: 4, overflowWrap: "anywhere" }}
                  >
                    {status.slug ?? t("articles.editor.noAddress")}
                  </Typography.Paragraph>
                  {writable ? (
                    <Button size="small" onClick={() => setDialog("slug")}>
                      {t(
                        status.slug
                          ? "articles.editor.changeAddress"
                          : "articles.editor.setAddress",
                      )}
                    </Button>
                  ) : null}
                </div>
                <Form layout="vertical" component="div">
                  <PostTagsField
                    id="article-tags"
                    value={tags}
                    disabled={!writable}
                    onChange={(next) => {
                      setTags(next);
                      autosaver.edit({ tags: next });
                    }}
                  />
                </Form>
                {status.latest_version > 0 ? (
                  <Button onClick={() => setDialog("versions")}>
                    {t("articles.editor.versions")}
                  </Button>
                ) : null}
                <Button danger onClick={remove}>
                  {t("articles.editor.delete")}
                </Button>
              </Flex>
            </Card>
          </SidePanel>
        </Col>
      </Row>
      {dialog === "publish" || dialog === "slug" ? (
        <SlugDialog
          publish={dialog === "publish"}
          firstPublish={status.first_published_at === undefined}
          published={published}
          currentSlug={status.slug}
          title={title}
          handle={handle}
          write={({ slug, allowReplies }) =>
            dialog === "publish" ? publish(slug, allowReplies) : writeSlug(slug)
          }
          onClose={() => setDialog(undefined)}
        />
      ) : null}
      {dialog === "versions" ? (
        <VersionsDrawer
          articleID={id}
          latestVersion={status.latest_version}
          onRestore={writable ? restore : undefined}
          onClose={() => setDialog(undefined)}
        />
      ) : null}
      <ConflictDialog
        open={saving.status === "conflict"}
        myText={() => `${autosaver.current.title}\n\n${autosaver.current.body}`}
        load={async () => {
          const fresh = await hubAPI.getMyArticle({ article_id: id });
          autosaver.reset(storedCopy(fresh));
          setStatus(fresh);
          load(storedCopy(fresh), fresh.images);
        }}
      />
    </Flex>
  );
}

function Count({ used, limit }: { used: number; limit: number }) {
  const { t, i18n } = useTranslation();
  const format = new Intl.NumberFormat(i18n.language);
  return (
    <Typography.Text type={used > limit ? "danger" : "warning"}>
      {t("articles.editor.characters", {
        used: format.format(used),
        limit: format.format(limit),
      })}
    </Typography.Text>
  );
}

/** "Saving", "Saved" with the time, or "Not saved" with Retry (ART-UI-003). */
function SaveStatus({
  snapshot,
  onRetry,
}: {
  snapshot: AutosaveSnapshot;
  onRetry: () => void;
}) {
  const { t } = useTranslation();
  const format = useDateTimeFormat();
  const notSaved =
    snapshot.status === "failed" || snapshot.status === "conflict";
  return (
    <Flex vertical gap="small" aria-live="polite">
      <Flex align="center" gap="small">
        <Typography.Text type={notSaved ? "danger" : "secondary"}>
          {notSaved
            ? t("articles.editor.notSaved")
            : snapshot.status === "saving"
              ? t("articles.editor.saving")
              : t("articles.editor.saved", {
                  time: format.time(new Date(snapshot.savedAt)),
                })}
        </Typography.Text>
        {snapshot.status === "failed" ? (
          <Button size="small" onClick={onRetry}>
            {t("articles.editor.retry")}
          </Button>
        ) : null}
      </Flex>
      {snapshot.invalid ? (
        <Typography.Text type="danger">
          {t(`articles.editor.invalid.${snapshot.invalid}`, {
            limit:
              snapshot.invalid === "title"
                ? MaxTitleLength
                : snapshot.invalid === "body"
                  ? MaxBodyLength
                  : MaxImages,
          })}
        </Typography.Text>
      ) : snapshot.error instanceof APIError && snapshot.error.status < 500 ? (
        // A refusal names its reason; a lost connection has nothing to add.
        <APIErrorAlert error={snapshot.error} />
      ) : null}
    </Flex>
  );
}
