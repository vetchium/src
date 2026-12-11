# T02 Database: Add Repeat rows, the repeat index, and repeat Timeline entries

## Requirements

PST-RPT-001, PST-RPT-004, PST-RPT-006, PST-RPT-007, PST-RPT-010,
PST-RPT-011, PST-TL-001, PST-TL-005, PST-TL-007, PST-TL-008, PST-FOL-005,
PST-RPL-013, PST-RET-001

## Guides

`agent-guides/database.md`, `backend/internal/db/AGENTS.md`,
`agent-guides/go.md`, `agent-guides/posts.md`

## Exemplars

- `db/migrations/00001_init.sql`: `hub_posts`, `hub_post_quotes`,
  `hub_timeline_entries`
- `backend/internal/db/queries/hub_quotes.sql`: `InsertHubQuotePost` (the
  insert with its audit CTE), `LockHubPostForQuote`,
  `IncrementHubPostQuoteCount`, and the quote row insert and delete
- `backend/internal/db/hub_quotes_integration_test.go`,
  `hub_timeline_integration_test.go`

## Steps

1. `db/migrations/00001_init.sql`. Edit in place: there are no `ALTER`
   migrations.
   - Add `'repeat'` to `vetchium.hub_post_kind`.
   - `hub_posts`: add `repeat_count integer NOT NULL DEFAULT 0 CHECK
     (repeat_count >= 0)` after `quote_count`.
   - Extend the kind `CHECK`. For `repeat`, every quote target column is
     set, `quote_target_type = 'timeline_post'`,
     `quote_owner_principal_type = 'hub_user'`, `body IS NULL`,
     `tag_oids IS NULL`, and `allow_replies = false`.
   - Add the partial unique index `hub_posts_live_repeat_idx` on
     `(author_hub_user_did, quote_target_id) WHERE kind = 'repeat' AND
     state = 'live'`.
2. Add `vetchium.hub_post_repeats`, shaped like `hub_post_quotes`:
   - columns `target_post_id` (FK to `hub_posts`, `ON DELETE CASCADE`),
     `repeat_post_id` (ID check), `repeater_hub_user_did`,
     `repeater_handle`, `repeater_tenant_id` (routing hint comment), and
     `created_at`;
   - primary key `(target_post_id, repeat_post_id)` and no list index.

   Keep it above the `updated_at` trigger loop if the loop covers it.
3. `hub_timeline_entries`:
   - Rename `post_created_at` to `entry_at`, with a comment: the post's
     `created_at` for a direct entry, the Repeat's for a repeat entry.
   - Add `repeater_hub_user_did uuid`, `repeater_handle text`, and
     `repeater_tenant_id text`, with a `CHECK` that all three are `NULL` or
     all are set.
   - Move `hub_timeline_entries_list_idx` and
     `hub_timeline_entries_age_idx` to `entry_at`.
   - Add `hub_timeline_entries_repeater_idx` on `(reader_hub_user_did,
     repeater_hub_user_did) WHERE repeater_hub_user_did IS NOT NULL`.
4. `backend/internal/db/queries/hub_posts.sql`:
   - Add `p.repeat_count` to the select lists of `ListHubPostsByAuthor`,
     `GetHubPostsByIDs`, and `GetHubLivePostsByIDs`. Keep the first two
     identical, because `postread.List` converts one row type to the other.
   - Add `AND p.kind <> 'repeat'` to `GetHubPostsByIDs`,
     `GetHubLivePostsByIDs`, `GetHubPostEditState`, `EditHubPost`,
     `RemoveHubPost`, and `SetHubPostAllowReplies` (PST-RPT-006).
   - `ListHubPostsByAuthor` keeps Repeats.
   - `CountHubPostsSince` keeps counting every kind.
5. Exclude `kind 'repeat'` from:
   - `GetHubPostForQuote` and `GetHubPostQuoteRefForRemoval` in
     `hub_quotes.sql`;
   - `GetHubPostForReply` in `hub_replies.sql`;
   - `ListHubLatestLivePosts` in `hub_follows.sql` (PST-FOL-005).
6. Add `backend/internal/db/queries/hub_repeats.sql`:
   - `InsertHubRepeatPost`: insert plus the audit `hub.post.repeated`, as
     `InsertHubQuotePost`. Gate it on the unique index with `ON CONFLICT
     DO NOTHING` and return the row.
   - `GetHubLiveRepeat` (author, target ID).
   - `RemoveHubRepeat`: removes the live Repeat, returns `post_id`,
     `version`, and the target owner DID and tenant, and audits
     `hub.post.unrepeated`.
   - `ListHubLiveRepeatTargets` (author, `target_ids text[]`) returns
     target IDs.
   - `InsertHubPostRepeat` and `DeleteHubPostRepeat` (`:execrows`) on the
     index.
   - `IncrementHubPostRepeatCount` and `DecrementHubPostRepeatCount`.
   - `DeleteHubPostRepeatsForCleanup` (target, batch 1,000).
   - `ListHubMutedOrBlockedAmong` (reader, `dids uuid[]`): DIDs the reader
     muted (`hub_user_mutes`) or blocked (`hub_relationships.is_blocked`).
7. `backend/internal/db/queries/hub_timeline.sql`:
   - Rename to `entry_at` everywhere, in lists, trims, keysets, and the
     age delete.
   - `InsertHubTimelineEntry` and `InsertHubTimelineEntries`: `ON CONFLICT
     (reader_hub_user_did, post_id) DO UPDATE SET` the repeater columns to
     `NULL` and `entry_at = EXCLUDED.entry_at`, `WHERE` the existing
     `repeater_hub_user_did IS NOT NULL` (PST-RPT-011).
   - Add `InsertHubTimelineRepeatEntry`, with `ON CONFLICT DO NOTHING`
     (the seen rule, PST-RPT-010).
   - `DeleteHubTimelineEntriesByAuthor` deletes `(author = X AND
     repeater_hub_user_did IS NULL) OR repeater_hub_user_did = X`
     (PST-TL-007).
   - `ListHubTimelineEntries` returns the repeater columns.
   - `ListHubPostsToFanOut` also returns `kind`, `quote_owner_did`,
     `quote_owner_address`, `quote_owner_tenant_id`, and
     `quote_target_id`.
8. `backend/internal/db/queries/hub_posts_retention.sql`: `RetireHubPosts`
   returns the Repeat target fields the purge needs to enqueue
   `hub-post-unrepeated` (T03).
9. Run `make sqlc`. Fix every Go caller that breaks on renamed fields
   (`PostCreatedAt` to `EntryAt`) or new row fields, with no behavior
   change beyond the queries above.

## Tests

- `backend/internal/db/hub_posts_integration_test.go`:
  - a `repeat` row with a body is refused;
  - a second live Repeat of one target by one author is a conflict, and
    one after removal is accepted;
  - `GetHubPostsByIDs` and `RemoveHubPost` ignore a Repeat ID.
- `backend/internal/db/hub_timeline_integration_test.go`:
  - a direct insert replaces a repeat entry (PST-RPT-011);
  - a repeat insert over an existing entry changes nothing;
  - delete by author keeps a third user's repeat entry and deletes that
    author's own repeat entries;
  - list and trim order by `entry_at`.
- New `backend/internal/db/hub_repeats_integration_test.go`: insert, the
  unique gate, remove, the index insert and delete with counts, cleanup
  batches, and `ListHubMutedOrBlockedAmong`.

## Checks

- `make sqlc`, `make sql-check`
- `make test-go`, `make test-go-static`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- `make migration-check` passes.
- No handler writes a Repeat yet.

## Carried over
