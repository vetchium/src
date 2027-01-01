# T02 Database: Store Articles, versions, and image references

## Requirements

ART-GEN-002, ART-GEN-005, ART-LIM-002, ART-SLG-002, ART-VER-001 to ART-VER-006,
ART-PUB-001 to ART-PUB-008, ART-IMG-002, ART-IMG-003, ART-RD-003, ART-RD-006,
ART-RD-007, ART-RET-001, ART-RET-002, PST-GEN-007, CS-TBL-001 to CS-TBL-003.

## Guides

`database.md`, `country-shards.md`, `articles.md`, `posts.md`.

## Exemplars

- `db/migrations/00001_init.sql`: `hub_posts`, `hub_post_revisions`,
  `hub_profile_picture_objects` with its indexes, the two loops at the end, and
  the down section.
- `backend/internal/db/queries/hub_posts.sql` (`InsertHubPost`, audit CTEs),
  `hub_profile.sql` and the picture queries, `org_logos` deletion queries.
- `backend/internal/db/hub_posts_integration_test.go`.

## Steps

1. Edit `db/migrations/00001_init.sql` in place (up and down):
   - `hub_post_kind` gains `article`; `hub_post_state` gains `unpublished`.
   - `hub_posts` checks: an `article` has no quote target and always a `NULL`
     `body`; only an `article` can be `unpublished`; `post` and `quote` keep
     their rules. Change the partial index on cleanup from `state <> 'live'` to
     `state IN ('removed', 'taken_down')`. Add a partial index on
     (author, `created_at` DESC, `post_id` DESC) for live posts of kind
     `article`.
   - `hub_articles`: `article_id` (post ID check), `author_hub_user_did`,
     `state` (`vetchium.hub_article_state`), `slug` nullable, `title` of the
     working copy, `tag_oids` (the `hub_posts_tags_check` rule and the catalog
     trigger), `revision` 1, `saved_revision` 0, `latest_version` 0,
     `created_at`, `updated_at`, `first_published_at`. Unique
     (author, slug). Index (author, `updated_at` DESC, `article_id` DESC).
     `published` and `unpublished` need a slug and `first_published_at`.
   - `hub_article_texts`: one row for each Article with the `body` of the
     working copy.
   - `hub_article_versions`: key (`article_id`, `version`); `title`, `body`,
     `tag_oids`, `excerpt`, `excerpt_truncated`, `reading_minutes`,
     `created_at`.
   - `hub_article_image_objects`: the columns of `hub_profile_picture_objects`
     with the limits of ART-IMG-006, and `unreferenced_at`, allowed only in
     state `active`. No unique index for each user.
   - `hub_article_image_refs`: key (`article_id`, `object_id`), with an index on
     `object_id`.
   - `hub_reply_texts.on_article boolean NOT NULL DEFAULT false`.
   Every table has `country_shard_id` last in its key and foreign keys, cascades
   from `hub_articles` or `hub_users`, and grants like its neighbours.
   `backend/internal/db` or `make migration-check` keeps lists of shard tables:
   add the new ones.
2. New `backend/internal/db/queries/hub_articles.sql`. Each write carries its
   audit CTE, with actions `hub.article.created`, `.autosaved`,
   `.version-saved`, `.slug-set`, `.published`, `.unpublished`, `.deleted`.
   Queries: insert with the plan and cap in the statement; lock one
   (`FOR NO KEY UPDATE`, returning state, revisions, title, slug, body, plan
   entitlement); update the working copy; insert a version; prune versions; set
   the slug; insert the Article post with fan-out row and the PST-POS-003 count;
   set the Article post live; set it `unpublished`; remove it; update it after a
   new version; delete the Article; list, count, and get the author's Articles;
   list and get versions; get a published Article by author and slug; get card
   fields by post IDs (never the body); replace image references (delete the
   ended ones, insert the new ones, set and clear `unreferenced_at`).
3. New `backend/internal/db/queries/hub_article_images.sql`: count unused, stage,
   read, activate, queue the expired uploads and the images unused for one hour,
   claim, retry, and complete a deletion, list due shards, and list active
   images by author and IDs.
4. Change existing queries:
   - `EditHubPost`, `GetHubPostEditState`, `RemoveHubPost`: refuse kind
     `article`.
   - `ListHubPostsByAuthor`: an optional kind filter.
   - Cleanup in `hub_replies.sql`, and `PurgeHubPosts` and
     `ListPurgeableHubPostShards`: `state IN ('removed', 'taken_down')` in place
     of `state <> 'live'`.
   - `RetireHubPosts`, `ListRetirableHubPostShards`: leave out kind `article`.
   - Purges of reply texts and reply revisions, with their shard lists: leave
     out a row with `on_article` and state `live`.
   - Settle of a reply: store `on_article`.
   - The fan-out read: a post is due when `live`, or an `unpublished` Article.
   Search `backend/` for every other `hub_posts` query, and apply PST-GEN-007.

## Tests

New `backend/internal/db/hub_articles_integration_test.go`: cap, plan gate,
slug uniqueness by author, version prune at 11, the reference replacement over
two Articles that share an image, no retirement after 5 years, no cleanup of an
`unpublished` post. Extend the retention and cleanup tests that exist.

## Checks

`make sqlc`, `make sql-check`, `make test-go`, `make test-go-static`,
`make fmt`.

## Acceptance

- `make migration-check` passes. Every existing Go test passes.

## Carried over
