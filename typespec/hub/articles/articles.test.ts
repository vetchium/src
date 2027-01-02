import assert from "node:assert/strict";
import test from "node:test";

import {
  ArticleImageIDs,
  type AutosaveArticleRequest,
  ImagePNG,
  isSlug,
  MaxBodyLength,
  MaxImageBytes,
  MaxImages,
  MaxSlugLength,
  MaxTitleLength,
  normalizeAutosaveArticleRequest,
  normalizeCreateArticleRequest,
  normalizeSlug,
  suggestSlug,
  validateAutosaveArticleRequest,
  validateCreateArticleRequest,
  validateDeleteArticleRequest,
  validateGetArticleRequest,
  validateGetArticleVersionRequest,
  validateListMyArticlesRequest,
  validatePublishArticleRequest,
  validateSaveArticleVersionRequest,
  validateSetArticleSlugRequest,
  validateUploadImageRequest,
} from "./articles.ts";
import { validateMeshGetArticleRequest } from "./mesh.ts";

const id = "0123456789abcdefghij0123456789abcdefghij";

// The same cases as articles_test.go.
const normalizeCases: [string, string][] = [
  ["Hello", "hello"],
  ["İ", "i\u0307"],
  ["Ａｂ１", "ab1"],
  ["cafe\u0301", "café"],
  ["ΟΔΟΣ", "οδος"],
  ["தமிழ்", "தமிழ்"],
  ["日本語", "日本語"],
  ["ℌello", "Hello"],
];

const validSlugs = [
  "a",
  "hello-world",
  "2027",
  "தமிழ்-மொழி",
  "日本語の記事",
  "i\u0307",
  "café",
  "οδος",
  "١٢",
  "a".repeat(MaxSlugLength),
  "日".repeat(MaxSlugLength),
];

const invalidSlugs = [
  "",
  "-a",
  "a-",
  "a--b",
  "a b",
  "a_b",
  "a.b",
  "a/b",
  "Hello",
  "İ",
  "ａｂ",
  "cafe\u0301",
  "a\u200db",
  "a\u200cb",
  "a\u034fb",
  "a\ufe0fb",
  "a\u3164b",
  "ℌ",
  "ǅ",
  "½",
  "a\u0000",
  "a".repeat(MaxSlugLength + 1),
  "日".repeat(MaxSlugLength + 1),
];

test("slugs are normalized and validated as in Go", () => {
  for (const [value, want] of normalizeCases)
    assert.equal(normalizeSlug(value), want, value);
  for (const value of validSlugs) assert.equal(isSlug(value), true, value);
  for (const value of invalidSlugs) assert.equal(isSlug(value), false, value);
});

test("a proposed slug is always valid", () => {
  const cases: [string, string][] = [
    ["Hello, World!", "hello-world"],
    ["  --Double -- hyphen--  ", "double-hyphen"],
    ["தமிழ் மொழி", "தமிழ்-மொழி"],
    ["日本語の記事。", "日本語の記事"],
    ["İstanbul", "i\u0307stanbul"],
    ["Ｆｕｌｌ　Ｗｉｄｔｈ", "full-width"],
    ["cafe\u0301", "café"],
    ["a\u200db", "a-b"],
    ["ℌello", "hello"],
    ["!!!", ""],
    ["a".repeat(MaxSlugLength + 1), "a".repeat(MaxSlugLength)],
    [`${"a".repeat(MaxSlugLength - 1)} b`, "a".repeat(MaxSlugLength - 1)],
  ];
  for (const [title, want] of cases) {
    assert.equal(suggestSlug(title), want, title);
    if (want !== "") assert.equal(isSlug(want), true, want);
  }
});

test("image references are distinct and in order of first use", () => {
  const first = "018f7e32-7b5a-7d31-8fd0-f7e2a852f144";
  const second = "118f7e32-7b5a-7d31-8fd0-f7e2a852f144";
  const body =
    `![a](article-image:${second})\n\`\`\`\n![b](article-image:${first})\n\`\`\`\n` +
    `![c](article-image:${second}) ![d](article-image:${first.toUpperCase()}) ` +
    "![e](article-image:short) ![f](https://example.com/a.png)";
  assert.deepEqual(ArticleImageIDs(body), [second, first]);
  assert.deepEqual(ArticleImageIDs("no images"), []);
});

function imageText(count: number): string {
  return Array.from(
    { length: count },
    (_, index) =>
      `![](article-image:018f7e32-7b5a-7d31-8fd0-${String(index).padStart(12, "0")})`,
  ).join("\n");
}

test("autosave validates each limit at its edge", () => {
  const base: AutosaveArticleRequest = {
    article_id: id,
    revision: 1,
    title: "",
    body: "",
  };
  const fields = (change: Partial<AutosaveArticleRequest>) =>
    validateAutosaveArticleRequest({ ...base, ...change });
  assert.deepEqual(fields({}), []);
  assert.deepEqual(fields({ title: "é".repeat(MaxTitleLength) }), []);
  assert.deepEqual(fields({ title: "é".repeat(MaxTitleLength + 1) }), [
    "title",
  ]);
  assert.deepEqual(fields({ title: "a\nb" }), ["title"]);
  assert.deepEqual(fields({ title: "a\u0000b" }), ["title"]);
  assert.deepEqual(fields({ body: "日".repeat(MaxBodyLength) }), []);
  assert.deepEqual(fields({ body: "日".repeat(MaxBodyLength + 1) }), ["body"]);
  assert.deepEqual(fields({ body: "a\u0000" }), ["body"]);
  assert.deepEqual(fields({ body: imageText(MaxImages) }), []);
  assert.deepEqual(fields({ body: imageText(MaxImages + 1) }), ["body"]);
  assert.deepEqual(fields({ article_id: "x", revision: 0 }), [
    "article_id",
    "revision",
  ]);
  assert.deepEqual(fields({ tags: ["a1", "b1", "c1", "d1"] }), ["tags"]);
  const normalized = normalizeAutosaveArticleRequest({
    ...base,
    title: "  Title  ",
    body: "  indented\n",
  });
  assert.equal(normalized.title, "Title");
  assert.equal(normalized.body, "  indented\n");
});

test("other Article requests report their fields", () => {
  const created = { title: "  Title " };
  assert.equal(normalizeCreateArticleRequest(created).title, "Title");
  assert.equal(created.title, "  Title ");
  assert.deepEqual(validateCreateArticleRequest({}), []);
  assert.deepEqual(
    validateCreateArticleRequest({ title: "a".repeat(MaxTitleLength + 1) }),
    ["title"],
  );
  assert.deepEqual(
    validateSaveArticleVersionRequest({ article_id: "x", revision: 1.5 }),
    ["article_id", "revision"],
  );
  assert.deepEqual(
    validateSetArticleSlugRequest({ article_id: id, slug: "A" }),
    ["slug"],
  );
  assert.deepEqual(
    validatePublishArticleRequest({ article_id: id, revision: 0 }),
    ["revision"],
  );
  assert.deepEqual(validateDeleteArticleRequest({ article_id: "x" }), [
    "article_id",
  ]);
  assert.deepEqual(
    validateGetArticleVersionRequest({ article_id: id, version: 0 }),
    ["version"],
  );
  assert.deepEqual(
    validateListMyArticlesRequest({
      state: "removed" as "draft",
      pagination_key: "",
      limit: 51,
    }),
    ["state", "pagination_key", "limit"],
  );
  assert.deepEqual(validateListMyArticlesRequest({ limit: 50 }), []);
  assert.deepEqual(
    validateGetArticleRequest({ owner: "BAD address", slug: "Bad" }),
    ["owner", "slug"],
  );
  assert.deepEqual(
    validateUploadImageRequest({
      content_type: ImagePNG,
      body: new Uint8Array(MaxImageBytes),
    }),
    [],
  );
  assert.deepEqual(
    validateUploadImageRequest({
      content_type: ImagePNG,
      body: new Uint8Array(MaxImageBytes + 1),
    }),
    ["body"],
  );
  assert.deepEqual(
    validateMeshGetArticleRequest({
      owner_hub_user_did: "x",
      viewer_hub_user_did: "x",
      viewer_handle: "x",
      slug: "X",
    }),
    ["owner_hub_user_did", "viewer_hub_user_did", "viewer_handle", "slug"],
  );
});
