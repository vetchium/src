import { randomUUID } from "node:crypto";
import type { APIResponse } from "@playwright/test";
import type {
  Article,
  ArticleImage,
  ArticleStatus,
  ArticleVersion,
  AutosaveArticleRequest,
  CreateArticleRequest,
  DeleteArticleRequest,
  GetArticleRequest,
  GetArticleVersionRequest,
  GetMyArticleRequest,
  ListArticleVersionsRequest,
  ListArticleVersionsResponse,
  ListMyArticlesRequest,
  ListMyArticlesResponse,
  MyArticle,
  PublishArticleRequest,
  SaveArticleVersionRequest,
  SetArticleSlugRequest,
  UnpublishArticleRequest,
} from "typespec/hub/articles/articles";
import { expect } from "./admin-fixtures.ts";
import type { HubAPI } from "./hub-api.ts";
import type { PostUser } from "./hub-posts.ts";

export type ArticleOperation =
  | "/articles/create"
  | "/articles/autosave"
  | "/articles/save-version"
  | "/articles/set-slug"
  | "/articles/publish"
  | "/articles/unpublish"
  | "/articles/delete"
  | "/articles/list-mine"
  | "/articles/count-mine"
  | "/articles/get-mine"
  | "/articles/list-versions"
  | "/articles/get-version"
  | "/articles/get";

/** Typed clients for the Article operations. Malformed input goes through
 * `raw`, `rawJSON`, and `upload`. */
export class HubArticlesAPI {
  constructor(readonly hub: HubAPI) {}

  /** Sends a fresh key unless the test names one, as a replay does. */
  create(
    body: CreateArticleRequest,
    user: PostUser,
    idempotencyKey?: string,
  ): Promise<APIResponse> {
    return this.hub.post("/articles/create", body, {
      token: user.token,
      idempotencyKey: keyOf(user, idempotencyKey),
    });
  }

  autosave(body: AutosaveArticleRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/articles/autosave", body, { token });
  }

  saveVersion(
    body: SaveArticleVersionRequest,
    user: PostUser,
    idempotencyKey?: string,
  ): Promise<APIResponse> {
    return this.hub.post("/articles/save-version", body, {
      token: user.token,
      idempotencyKey: keyOf(user, idempotencyKey),
    });
  }

  setSlug(body: SetArticleSlugRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/articles/set-slug", body, { token });
  }

  publish(body: PublishArticleRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/articles/publish", body, { token });
  }

  unpublish(
    body: UnpublishArticleRequest,
    token: string,
  ): Promise<APIResponse> {
    return this.hub.post("/articles/unpublish", body, { token });
  }

  remove(body: DeleteArticleRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/articles/delete", body, { token });
  }

  listMine(body: ListMyArticlesRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/articles/list-mine", body, { token });
  }

  countMine(token: string): Promise<APIResponse> {
    return this.hub.post("/articles/count-mine", undefined, { token });
  }

  getMine(body: GetMyArticleRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/articles/get-mine", body, { token });
  }

  listVersions(
    body: ListArticleVersionsRequest,
    token: string,
  ): Promise<APIResponse> {
    return this.hub.post("/articles/list-versions", body, { token });
  }

  getVersion(
    body: GetArticleVersionRequest,
    token: string,
  ): Promise<APIResponse> {
    return this.hub.post("/articles/get-version", body, { token });
  }

  get(body: GetArticleRequest, token: string): Promise<APIResponse> {
    return this.hub.post("/articles/get", body, { token });
  }

  /** The body is the raw image; a missing header is left out. */
  upload(
    contentType: string,
    body: Buffer,
    options: { token?: string; idempotencyKey?: string },
  ): Promise<APIResponse> {
    const headers: Record<string, string> = { "Content-Type": contentType };
    if (options.token) headers.Authorization = `Bearer ${options.token}`;
    if (options.idempotencyKey) {
      headers["Idempotency-Key"] = options.idempotencyKey;
    }
    return this.hub.request.post(
      `${this.hub.origin}/api/hub/articles/upload-image`,
      { data: body, headers },
    );
  }

  /** A body of any shape, for validation cases. */
  raw(
    operation: ArticleOperation,
    body: unknown,
    token?: string,
    idempotencyKey?: string,
  ): Promise<APIResponse> {
    return this.hub.post(operation, body, {
      ...(token ? { token } : {}),
      ...(idempotencyKey ? { idempotencyKey } : {}),
    });
  }

  /** A body that is not JSON. */
  rawJSON(
    operation: ArticleOperation,
    body: string,
    token?: string,
    idempotencyKey?: string,
  ): Promise<APIResponse> {
    return this.hub.postRaw(operation, body, {
      ...(token ? { token } : {}),
      ...(idempotencyKey ? { idempotencyKey } : {}),
    });
  }
}

/** Records the key a write sends, or a fresh one, for cleanup. */
function keyOf(user: PostUser, idempotencyKey?: string): string {
  const key = idempotencyKey ?? `e2e-article-${randomUUID()}`;
  user.keys.push(key);
  return key;
}

async function expectJSON<T>(
  response: APIResponse,
  status: number,
): Promise<T> {
  expect(response.status(), await response.text()).toBe(status);
  expect(response.headers()["cache-control"]).toBe("no-store");
  return (await response.json()) as T;
}

export const expectMyArticle = (response: APIResponse, status = 200) =>
  expectJSON<MyArticle>(response, status);
export const expectStatus = (response: APIResponse) =>
  expectJSON<ArticleStatus>(response, 200);
export const expectArticle = (response: APIResponse) =>
  expectJSON<Article>(response, 200);
export const expectArticleList = (response: APIResponse) =>
  expectJSON<ListMyArticlesResponse>(response, 200);
export const expectVersionList = (response: APIResponse) =>
  expectJSON<ListArticleVersionsResponse>(response, 200);
export const expectVersion = (response: APIResponse) =>
  expectJSON<ArticleVersion>(response, 200);
export const expectImage = (response: APIResponse) =>
  expectJSON<ArticleImage>(response, 201);

export interface PublishedArticle {
  id: string;
  slug: string;
  revision: number;
}

/** Creates a draft, writes the text, sets a slug, and publishes. */
export async function publishArticle(
  api: HubArticlesAPI,
  author: PostUser,
  draft: {
    title?: string;
    body?: string;
    slug?: string;
    allowReplies?: boolean;
  } = {},
): Promise<PublishedArticle> {
  const title = draft.title ?? "An Article";
  const slug = draft.slug ?? `article-${randomUUID()}`;
  const created = await expectMyArticle(await api.create({}, author), 201);
  const saved = await expectStatus(
    await api.autosave(
      {
        article_id: created.article_id,
        revision: created.revision,
        title,
        body: draft.body ?? "Some words.",
      },
      author.token,
    ),
  );
  await expectStatus(
    await api.setSlug({ article_id: created.article_id, slug }, author.token),
  );
  const published = await expectStatus(
    await api.publish(
      {
        article_id: created.article_id,
        revision: saved.revision,
        ...(draft.allowReplies === undefined
          ? {}
          : { allow_replies: draft.allowReplies }),
      },
      author.token,
    ),
  );
  return { id: created.article_id, slug, revision: published.revision };
}
