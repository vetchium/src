# T01 Contracts: Declare Hub Articles and the Article kind of a post

## Requirements

ART-LIM-001, ART-LIM-003, ART-SLG-001, ART-ID-001, ART-IMG-001, ART-RD-002,
ART-RD-005, ART-RD-006, ART-RD-007, ART-RD-008, ART-RD-009, ART-RET-002.

## Guides

`typespec.md`, `go.md`, `typescript.md`, `articles.md`, `posts.md`.

## Exemplars

- `typespec/hub/posts/posts.{tsp,go,ts}` and their tests (ID pattern, `IsBody`,
  `Normalize`, `Validate`, tag validation, the create idempotency extensions).
- `typespec/hub/posts/mesh.{tsp,go,ts}` (relay and peer interfaces, viewer
  fields).
- `typespec/hub/profile/picture.*` (a binary upload).
- `typespec/problem/hub/posts.*`; `HubPostTagUnknownError` for a problem with an
  extension member.

## Steps

1. New `typespec/hub/articles/articles.{tsp,go,ts}`, namespace
   `Vetchium.Hub.Articles`, with the 14 operations of the API table in
   `BRIEF.md`, their exact problem types, and `Cache-Control: no-store`.
   Models:
   - `ArticleID` is `Vetchium.Hub.Posts.PostID`. Scalars `ArticleTitle`,
     `ArticleBody`, `ArticleSlug`. Enum `ArticleState`: `draft`, `published`,
     `unpublished`.
   - `ArticleStatus`: `article_id`, `state`, `slug?`, `revision`,
     `latest_version` (0 when none), `has_unsaved_changes` (the working copy
     differs from the newest version), `updated_at`, `first_published_at?`.
   - `MyArticle`: spreads `ArticleStatus`; `title`, `body`, `tags?`, `images`.
   - `MyArticleSummary`: spreads `ArticleStatus`; `title`.
   - `ArticleVersionSummary`: `version`, `title`, `created_at`.
     `ArticleVersion` adds `body`, `tags?`, `images`.
   - `ArticleCounts`: `draft`, `published`, `unpublished`, `limit`.
   - `ArticleImage`: `image_id` (lowercase UUID), `url`, `width`, `height`.
   - `Article`: `post` (a `Post` with `kind` `article`), `body`, `images`.
   - A working copy can have an empty title and an empty body.
2. Constants in Go and TypeScript: `MaxTitleLength` 200, `MaxBodyLength`
   200000, `MaxSlugLength` 80, `MaxArticles` 200, `MaxImages` 25,
   `MaxVersions` 10, `MaxUnusedImages` 50, `MaxImageBytes` 8388608,
   `ExcerptLength` 1000.
3. Helpers with tests in both languages, on the same table of cases:
   `NormalizeSlug`, `IsSlug`, `ArticleImageIDs(body)` (distinct, in order of
   first use, pattern `article-image:<uuid>`). TypeScript also exports
   `suggestSlug(title)`: normalize, replace each run of other characters with
   one hyphen, trim hyphens, cut at 80 code points without a trailing hyphen.
   Cases: Tamil with vowel signs and virama, Japanese, `İ`, full-width letters,
   a decomposed `é`, a zero-width joiner, a leading, trailing, and double
   hyphen, 80 and 81 code points. Add `golang.org/x/text` to `typespec/go.mod`
   at the version `backend/go.mod` uses.
4. New `typespec/hub/articles/mesh.{tsp,go,ts}`: `MeshGetArticleRequest`
   (`owner_hub_user_did`, viewer fields, `slug`), `MeshArticle` (`post` a
   `MeshPost`, `body`, `images`), and both interfaces.
5. New `typespec/problem/hub/articles.{tsp,go,ts}`: `hub-article-not-found` 404,
   `hub-article-conflict` 409, `hub-article-slug-taken` 409,
   `hub-article-limit-reached` 429, `hub-article-incomplete` 422 with `missing`
   (`slug`, `title`, `body`), `hub-article-image-invalid` 422,
   `hub-article-image-too-large` 413, `hub-article-image-limit-reached` 429.
6. `typespec/hub/posts/posts.*`: `PostKind` gains `article`. `EmbeddedPost.body`
   becomes optional, absent only when `kind` is `article`. New `ArticleCard`
   (ART-RD-002) and optional `article`, present only when `kind` is `article`.
   `ListPostsRequest` gains `kind?`, only `article`. `MeshListPostsRequest` gains
   the same.
7. `typespec/federation/posts.*`: the result of `hub-post-reply-register` gains
   `on_article` (boolean).
8. Import the new files where `typespec/hub/hub.*` and the contract tests list
   theirs. Make every consumer of `Post.body` compile (`backend/`, `hub-ui/`,
   `playwright/`). Render nothing new in the portal yet.

## Tests

Go and TypeScript contract tests beside each file: every limit at its edge, each
normalization, `validation-failed` field names, JSON shape of a `Post` of each
kind.

## Checks

`make typespec-check`, `cd backend && go build ./... && go vet ./...`,
`make hub-ui-check`, `make playwright-check`, `make fmt`.

## Acceptance

- The OpenAPI output has the 14 operations, and the compile has no warning.
- A `Post` of kind `post` or `quote` encodes exactly as before.

## Carried over
