# T04 Hub API: Write, version, and publish Articles

## Requirements

ART-GEN-002, ART-GEN-003, ART-GEN-005, ART-LIM-001 to ART-LIM-003, ART-ID-001,
ART-SLG-001 to ART-SLG-003, ART-VER-001 to ART-VER-007, ART-PUB-001 to
ART-PUB-005, ART-PUB-008, ART-IMG-002, ART-IMG-003, ART-IMG-005, ART-IMG-007,
ART-RD-003, ART-RD-004, ART-RD-007 to ART-RD-009.

## Guides

`go.md`, `backend.md`, `database.md`, `country-shards.md`, `articles.md`,
`posts.md`.

## Exemplars

- `backend/handlers/hub/posts/posts.go`: `Create` (`RunIdempotent`, cap, plan,
  own Timeline entry), `SetReplies`, `signKey`, `verifyKey`, `unknownTags`.
- `backend/internal/postread/postread.go` for reads.

## Steps

1. New package `backend/internal/articletext`: `Excerpt(body) (string, bool)`
   (ART-RD-003) and `ReadingMinutes(body)` (ART-RD-004). Pure functions, linear
   in the length of the text.
2. New package `backend/internal/articles`: one function that, in the caller's
   transaction, makes a version from the locked working copy (insert, prune,
   references, and the Article post when published), and one that replaces the
   image references. Every handler uses these.
3. `backend/handlers/hub/articles/`: `create.go`, `autosave.go`,
   `versions.go`, `slug.go`, `publish.go`, `delete.go`, `read.go` with the
   operations of `BRIEF.md`. Each write opens one `shardtx` transaction and locks
   the Article first. Order of refusals: not found, plan, conflict, then the
   specific problem. Save version of a published Article refuses an empty title
   or text with `hub-article-incomplete`.
4. Map a unique violation of the slug index to `hub-article-slug-taken`.
5. Share `tagOIDs`, `unknownTags`, the post cap, and the own-entry helper with
   the posts handlers by moving them to an internal package, not by copying.
6. Register the routes in `backend/internal/routes/hub_routes.go`.

## Tests

Unit tests for `articletext`: no blank line in 1,000 code points, a fence and a
`$$` block over the cut, CJK, an emoji at the cut, an empty text, a text of
200,000 code points. Integration tests: two autosaves with one revision, a
replayed Save version, publish, unpublish, publish again with the same
`created_at` and replies kept, delete in each state, and the plan after a
downgrade.

## Checks

`make test-go`, `make test-go-static`, `make test-go-lint`, `make fmt`.

## Acceptance

- No log line or audit payload holds a title, a text, or a slug.

## Carried over
From T02: the queries are in `hub_articles.sql`. One write goes:
`LockHubArticle`, then `GetHubArticleContent` (text, newest text, plan), the
write, then `LockHubArticleImagesForRefs` and `ReplaceHubArticleImageRefs` with
the IDs of the working text plus the newest version's text (`delete` passes
none, before `DeleteHubArticle`). Every write needs the Article lock first: the
reference queries do not check the Article's author. `save-version` runs
`InsertHubArticleVersion`, `PruneHubArticleVersions` (keep
`MaxVersions`), and, when published, `UpdateHubArticlePostForVersion`. The first
publish uses `InsertHubArticlePost`, which makes the fan-out row but not the
author's own Timeline entry (ART-PUB-003); add that entry in the handler. A
later publish uses `SetHubArticlePostLive`. A duplicate slug is the unique
violation of `hub_articles_author_slug_idx`. `InsertHubArticle` reports
`inserted_rows`, `limit_reached`, and `user_active`. The database has no length
checks for titles, texts, or slugs.
From T03: `handlers/hub/articles` exists with `entitledPlans` and
`planRequired` in `upload_image.go`. Sign image URLs with
`s.ArticleImages.SignArticleImageGet` (one hour); read the named images with
`ListActiveHubArticleImages`.
