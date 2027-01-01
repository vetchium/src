# Articles brief

## Summary

A Hub user on Silver or higher writes long Markdown Articles with images in the
Hub portal. Autosave keeps one private working copy. Save version and Publish
make versions, and the newest 10 stay. A published Article has a slug under the
author's address and appears in followers' Timelines like a post. Every Hub user
can read it, reply to it, quote it in a post, and repeat it. The author's tenant
keeps the text and the images. Other tenants read them from there.

## Questions and answers

| Question | Answer |
| --- | --- |
| Who writes Articles | Silver and above |
| When is a version made | By an explicit save. The developer then asked for autosave as the default, and "Save version", which always makes a version. |
| A save of a published Article | Readers see the new version at once. Autosaved text stays private. |
| Unpublish | Hides the Article, and keeps its replies, quotes, and counts for the next publish. Delete is for good. |
| URL | `/u/<handle-or-alias>/articles/<slug>`. The slug can change at any time. No redirect. At most 80 characters, letters of any script. |
| Image of an old version | Deleted when the current and published texts drop it |
| Rendering | GitHub-flavored Markdown with code colors, math, and Mermaid, from maintained libraries with a liberal license |
| Limits | 200,000 characters and 200 Articles. The design must allow higher limits later: Articles can become books. |
| Timeline card | The first part of the Article, rendered |
| Repeat | Yes, like a post |
| Retention | Until the author deletes the Article |
| Pagination | Each list that can pass 100 rows. A list below 100 rows has none. |

## API

All are `POST` by an authenticated Hub user. Every one can return
`invalid-json`, `validation-failed`, and `hub-authentication-required`.

| Operation | Request | Success | Problems |
| --- | --- | --- | --- |
| `/api/hub/articles/create` | `title?`, `Idempotency-Key` | `201` `MyArticle` | `hub-plan-required`, `hub-article-limit-reached`, `idempotency-key-conflict` |
| `/api/hub/articles/autosave` | `article_id`, `revision`, `title`, `body`, `tags?` | `200` `ArticleStatus` | `hub-article-not-found`, `hub-article-conflict`, `hub-plan-required`, `hub-post-tag-unknown` |
| `/api/hub/articles/save-version` | `article_id`, `revision`, `Idempotency-Key` | `200` `ArticleStatus` | `hub-article-not-found`, `hub-article-conflict`, `hub-article-incomplete` (published only), `hub-plan-required`, `idempotency-key-conflict` |
| `/api/hub/articles/set-slug` | `article_id`, `slug` | `200` `ArticleStatus` | `hub-article-not-found`, `hub-article-slug-taken`, `hub-plan-required` |
| `/api/hub/articles/publish` | `article_id`, `revision`, `allow_replies?` | `200` `ArticleStatus` | `hub-article-not-found`, `hub-article-conflict`, `hub-article-incomplete`, `hub-plan-required`, `hub-post-limit-reached` |
| `/api/hub/articles/unpublish` | `article_id` | `204` | `hub-article-not-found` |
| `/api/hub/articles/delete` | `article_id` | `204` | `hub-article-not-found` |
| `/api/hub/articles/list-mine` | `state?`, `limit?`, `pagination_key?` | `200` `ListMyArticlesResponse` | `invalid-pagination-key` |
| `/api/hub/articles/count-mine` | none | `200` `ArticleCounts` | none |
| `/api/hub/articles/get-mine` | `article_id` | `200` `MyArticle` | `hub-article-not-found` |
| `/api/hub/articles/list-versions` | `article_id` | `200` `ListArticleVersionsResponse` | `hub-article-not-found` |
| `/api/hub/articles/get-version` | `article_id`, `version` | `200` `ArticleVersion` | `hub-article-not-found` |
| `/api/hub/articles/upload-image` | image bytes, `Idempotency-Key` | `201` `ArticleImage` | `hub-plan-required`, `hub-article-image-too-large`, `hub-article-image-invalid`, `hub-article-image-limit-reached`, `idempotency-key-conflict` |
| `/api/hub/articles/get` | `owner`, `slug` | `200` `Article` | `hub-post-not-found`, `hub-post-unavailable` |
| `/api/hub/posts/list` | adds `kind?`, only `article` | as now | as now |

Mesh: `/mesh/articles/get` (relay) and `/api/mesh/articles/get` (peer).
`MeshListPostsRequest` also carries `kind`.

## UI

The table "Hub portal" in `agent-guides/articles.md`.

## Out of scope

Org posts and Articles, co-authors, comments on the text, approval,
notifications, public pages, Article search, books, and the demo video.
