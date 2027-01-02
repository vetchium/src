# Posts

Applies to Hub timeline posts, replies, quotes, repeats, tags, follows, the
Timeline feed, and blocks and mutes between Hub users: contracts, tables, handlers,
mesh reads, commands, events, workers, and Hub portal screens.

## Terms

| Term | Meaning |
| --- | --- |
| Post | A top-level timeline post (`kind` `post`), a quote post (`kind` `quote`), or a published Article (`kind` `article`, [`articles.md`](articles.md)) |
| Repeat | A `hub_posts` row with `kind` `repeat` and no words that shares a post with the repeater's followers. It is not a Post. |
| Original | The post a Repeat shares |
| Reply | Text below a post. A sub-reply is a reply below a top-level reply. |
| Words | The body text a Hub user writes |
| Structure | The rows that order replies under a post. The post owner's tenant keeps them. |
| Reply copy | The post owner's tenant's copy of a reply's words, kept for fast thread reads |
| Remove | Clear the words and change the state. The row stays. |
| Address | A handle or an active alias (`hub-profile.md`) |
| Relationship row | The row in user A's home tenant that holds whether another user B follows A and whether A blocks B |
| Relationship copy | The row in user A's home tenant that holds A's follow state toward B and whether B blocks A |
| Timeline | The feed of the signed-in user's own posts and the posts of users they follow |
| Timeline entry | A reference to one post in one reader's Timeline: author, post ID, entry time, and the repeater when a Repeat delivered it. No words. |
| Direct entry | A Timeline entry with no repeater |
| Repeat entry | A Timeline entry that a Repeat delivered |
| Follower range | The approximate follower count shown on a profile |

## General

- **PST-GEN-001** Only an authenticated Hub user reads or writes posts,
  replies, quotes, follows, blocks, mutes, and user search. There is no
  anonymous read.
- **PST-GEN-002** Render words as plain text. Keep internal whitespace and line
  breaks. Trim surrounding whitespace. Refuse U+0000 as `validation-failed`.
- **PST-GEN-003** A post body and a reply body each hold 1 to 512 Unicode code
  points after trimming. Keep the limit in one Go constant and the TypeSpec
  `@maxLength`. A quote body follows the post rule.
- **PST-GEN-004** Audit every committed write in the same transaction as the
  change. The audit record never holds words.
- **PST-GEN-005** A post or reply is never hard-deleted on request. Removal
  clears the words and changes the state (PST-POS-007, PST-RPL-011).
- **PST-GEN-006** No notifications, mentions, media, reactions, follow
  requests, private accounts, Org follows, search across all regions at
  once, follow suggestions, or tag pages in this build. Only an Article has
  images.
- **PST-GEN-007** [`articles.md`](articles.md) wins for a post of kind
  `article`. Its state `unpublished` is not live: every read, reply, quote, and
  Repeat treats it as missing. Cleanup selects the states `removed` and
  `taken_down`, never "not live". A `hidden` post or reply is also not live,
  except to its author's own reads (MOD-PST-006).

## IDs

- **PST-ID-001** A post ID and a reply ID have 40 characters: a 20-character
  XID (`github.com/rs/xid`, base32hex `[0-9a-v]`), then 20 characters from
  `[0-9a-z]` from `crypto/rand` with rejection sampling.
- **PST-ID-002** The initiating tenant mints the ID before any network call.
- **PST-ID-003** Store the ID as `text COLLATE "C"` with a `CHECK` on
  `^[0-9a-v]{20}[0-9a-z]{20}$`. Validate the same pattern in each request.
- **PST-ID-004** Never use the XID time as `created_at`.

## Ownership

| Data | Authority | Copy |
| --- | --- | --- |
| Post words, tags, Allow replies, counts, revisions | Post author's home tenant | None |
| Reply words, revisions, state | Reply author's home tenant | Reply copy in the post owner's tenant |
| Reply structure, hidden state | Post owner's home tenant | None |
| Quote index (`hub_post_quotes`) | Target post owner's tenant | None |
| Repeat row | Repeater's home tenant | None |
| Repeat index (`hub_post_repeats`), repeat count | Original owner's tenant | None |
| B follows A, A blocks B (relationship row) | A's home tenant | Relationship copy in B's home tenant |
| Follower count | The followed user's home tenant | None |
| Timeline entries | The reader's home tenant | None |
| Mutes | Muter's home tenant | None |

- **PST-OWN-001** The reply author's tenant is the authority for reply words.
  The post owner's tenant keeps the reply copy. An edit or a removal reaches
  the copy by event.
- **PST-OWN-002** A removal of a reply clears the reply copy in the post
  owner's tenant.
- **PST-OWN-003** No tenant keeps a copy of a remote post's words, a remote
  display name, or a remote picture URL. A row may keep a remote permanent
  handle and the account's `country_shard` number, never its tenant
  (CS-TBL-004). The tenant that holds the number is read from the copy of the
  table when the row is used.
- **PST-OWN-004** A backend reference is (owner principal type, owner DID,
  target ID). A browser reference is (owner address, target ID). The browser
  never gets a DID (PROF-GEN-006).

## Posts

- **PST-POS-001** Only a Hub user on `hub-silver-tier` or higher creates a
  top-level post. Put `hub_plan_oid = ANY(...)` in the insert statement.
  Refuse with `hub-plan-required`.
- **PST-POS-002** Every tier creates a quote post (PST-QTE-001).
- **PST-POS-003** A Hub user creates at most 100 posts (top-level, quote, and
  Repeat, any state) in a rolling 24 hours. The insert statement counts the
  author's rows in the window and inserts only below the cap, with no lock
  (`InsertHubPost`, `InsertHubQuotePost`, `InsertHubRepeatPost`). One user's
  parallel requests can overshoot the cap by the number in flight. Refuse with
  `hub-post-limit-reached` (`429`).
- **PST-POS-013** `create` and `create-quote` take an `Idempotency-Key`
  (`handlerauth.RunIdempotent`, 24-hour replay, bound to the author's DID).
  Read the new post in the same transaction, so a replay answers the same
  post. `create-quote` reads its target before the transaction. It skips that
  read when `handlerauth.Recorded` finds an answer for the key.
- **PST-POS-004** A post has `allow_replies`, a boolean. The default is
  `true`. There is no quote policy and no lock: every user that the owner did
  not block may quote a live post (PST-QTE-003).
- **PST-POS-005** The author changes `allow_replies` at any time with
  `set-replies`. A change affects only new replies. Existing replies stay, and
  their authors may still edit and remove them.
- **PST-POS-006** The author edits a live post for 30 minutes after
  `created_at`. An edit changes the words and the tags together. The request
  carries the current `revision`. A stale revision returns
  `hub-post-conflict`. A closed window returns `hub-post-edit-closed`. An edit
  keeps the old body and tags in `hub_post_revisions`, adds 1 to `revision`
  and `version`, and sets `edited_at`. No one reads old revisions in this
  build.
- **PST-POS-007** The author removes a post. Removal sets state `removed`,
  sets the body to `NULL`, sets `removed_at`, deletes its revisions, and adds
  1 to `version` in one transaction. Then post cleanup runs (PST-RPL-013).
- **PST-POS-008** After a downgrade below Silver, a top-level post is frozen.
  An edit needs Silver (`hub-plan-required`). Removal and `set-replies` stay
  allowed. A quote post is never frozen.
- **PST-POS-009** A post read returns `post_id`, owner card fields from the
  owner's tenant (handle, active alias, display name, picture URL), `kind`,
  body, `tags` (omitted when none), `allow_replies`, reply count, quote count,
  repeat count (read from `hub_post_counters`; a post with no row reads 0;
  the counts lag by up to 1 minute, PST-RPL-014), `edited` (`revision > 1`), `created_at`, the quote target,
  `blocked_by_owner` (PST-REL-008), and `viewer_repeated` (PST-RPT-008).
- **PST-POS-010** A removed or taken-down post returns `hub-post-not-found`.
- **PST-POS-011** Profile posts list newest first by `(created_at, post_id)`,
  default limit 20, maximum 50. Only live posts.
- **PST-POS-012** An administrator hides or deletes a post ([`moderation.md`](moderation.md),
  MOD-PST). `moderation.md` wins where a rule here names the states of a post.

## Tags

- **PST-TAG-001** A post or quote has 0 to 3 tags from the Opening tag
  catalog (OPN-TAG-001). The mesh and the API carry OIDs only (OPN-TAG-012).
- **PST-TAG-002** Contract validation refuses a malformed OID, more than 3,
  or a repeat, with `validation-failed` naming `tags` or `tags.<index>`.
- **PST-TAG-003** The write statement refuses an OID missing from the catalog
  with `hub-post-tag-unknown` (`422`), listing each unknown OID once, and
  writes nothing. A deprecated tag is accepted. The picker does not offer it
  unless the post already has it.
- **PST-TAG-004** Store tags in `hub_posts.tag_oids text[]`, `NULL` when
  none, checked for count, nulls, repeats, and format. The trigger
  `vetchium.check_opening_tag_oids` refuses an OID missing from
  `vetchium.opening_tags`.
- **PST-TAG-005** The portal shows each tag by OPN-TAG-004 and OPN-TAG-005.
  A tag is not a link.

## Replies

- **PST-RPL-001** Every tier replies. A Hub user writes at most 500 replies
  (any state) in a rolling 24 hours. The `Prepare` hook transaction
  (PST-RPL-005) inserts the pending row only below the cap: the insert counts
  the replier's rows, with no lock. One user's parallel requests can overshoot
  the cap by the number in flight. Refuse with `hub-post-limit-reached`.
- **PST-RPL-002** Nesting is post, top-level reply, sub-reply. A sub-reply's
  parent is a top-level reply. A `parent_reply_id` that names a sub-reply is
  refused as `validation-failed`. A reply that answers a sub-reply is a
  sub-reply of the same parent with a reply target (PST-RPL-017).
- **PST-RPL-003** The post owner's tenant refuses a reply when the post is not
  live (`hub-post-not-found`), `allow_replies` is false and the replier is not
  the post owner (`hub-post-replies-closed`, `409`), the post owner blocked
  the replier (`hub-post-reply-refused`, `403`), or the parent reply is not in
  the post or not live (`hub-reply-not-found`). The rule applies to top-level
  replies and sub-replies. The handler reads the post and the parent with
  plain `SELECT`s and takes no lock, so a reply can land shortly after the
  owner closes replies or hides the parent. If the post row is gone, the
  foreign key rejects the insert, and the handler answers `hub-post-not-found`
  through a savepoint (`insertReply`).
- **PST-RPL-004** Before a sub-reply, the replier's hub-api reads the parent
  reply's author from the post owner's tenant. If that author is not the post
  owner, it asks the parent author's tenant (`/mesh/blocks/check`). A block
  returns `hub-post-reply-refused`. An unavailable region returns
  `hub-post-unavailable` (`503`). The check fails closed. The replier's
  tenant stores the parent author's DID in
  `hub_reply_texts.parent_author_hub_user_did`.
- **PST-RPL-005** The reply is the command `hub-post-reply-register` with the
  replier as initiator and the post owner as authority. The payload has the
  post reference, the reply ID, the parent reply ID, the replier's handle,
  and the words.
- **PST-RPL-006** The `Prepare` hook inserts the `hub_reply_texts` row as
  `pending` with the operation ID and writes the audit event.
- **PST-RPL-007** The handler inserts the `hub_post_replies` row with the reply
  copy, one `hub_post_count_deltas` row (reply 1, and for a sub-reply child 1
  and child row 1), and the audit event, in one transaction. It updates no
  shared row, so replies to one post run in parallel and never wait for the
  fan-out job (PST-TL-003).
- **PST-RPL-008** The `Settle` hook changes a `pending` row to `live` and
  clears the operation ID on success. It deletes a `pending` row on a
  rejection or an abandon. It changes no row in another state.
- **PST-RPL-009** The `reap-hub-pending-replies` job deletes `pending` rows
  whose operation is past `expires_at`. In the same transaction it writes an
  audit event and enqueues `hub-reply-removed` to the post owner. The command
  can reach the owner's tenant before it expires, so a reply copy can exist
  there.
- **PST-RPL-010** The reply author edits a live reply for 30 minutes, as in
  PST-POS-006, with `hub_reply_revisions`. The edit enqueues
  `hub-reply-edited` to the post owner. The receiver updates the reply copy.
- **PST-RPL-016** The reply author's tenant refuses an edit with
  `hub-post-reply-refused` when its relationship copy says the post owner or
  the parent reply's author blocked the author (PST-REL-006). Removal stays
  allowed.
- **PST-RPL-017** `reply` takes an optional `reply_to_reply_id`, only with
  `parent_reply_id` (`validation-failed` naming `reply_to_reply_id`). It names
  the sub-reply the new sub-reply answers.
  - The replier's hub-api reads the target as PST-RPL-004 reads the parent.
    A target that is not live or whose parent is not `parent_reply_id` returns
    `hub-reply-not-found`. A block by the target's author returns
    `hub-post-reply-refused`, unless that author is the post owner or the
    replier. The check fails closed.
  - The command payload carries `reply_to_reply_id`. The post owner's tenant
    refuses a target that is not a live sub-reply of the parent
    (`hub-reply-not-found`). It stores `reply_to_reply_id` and the target
    author's permanent handle `reply_to_handle` on the structure row.
  - The replier's tenant stores the target author's DID in
    `hub_reply_texts.reply_to_author_hub_user_did`. The edit check of
    PST-RPL-016 includes that author.
  - A later removal or hide of the target changes nothing on the new reply.
- **PST-RPL-011** The reply author removes a `live`, `hidden`, or
  `post_removed` reply. The author's tenant sets `removed`, clears the body,
  and deletes its revisions. It enqueues `hub-reply-removed` only for a `live`
  or `hidden` reply, because post cleanup deleted the structure of a removed
  post. The receiver sets the
  structure row to `author_removed` and clears the reply copy.
- **PST-RPL-012** The post owner hides and unhides a reply (`hidden_by_owner`,
  `live`). The words stay in the reply author's tenant.
- **PST-RPL-013** Post cleanup: the `clean-removed-hub-posts` job runs one
  step in each commit and audits it. It starts a post one minute after
  `removed_at`, longer than the 30 s `statement_timeout`. The reply, quote,
  and Repeat receivers insert their row only `WHERE EXISTS` a live post (and,
  for a sub-reply, a live parent), in the one statement that inserts it, so a
  removal that commits after their reads leaves a race window of that
  statement, which has committed or aborted by then. A refused reply answers
  `hub-post-not-found` or `hub-reply-not-found`, as does a foreign-key
  violation of a purged post or parent. Steps, in order: enqueue
  `hub-post-removed` to at most 100 distinct reply authors and record the
  last one; delete at most 1,000 structure rows that have no child row; delete
  at most 1,000 quote rows; delete at most 1,000 repeat index rows; mark the
  post done (`cleanup_done_at`). The
  receiver sets that author's `pending`, `live`, and `hidden` replies on the
  post to `post_removed` and clears the operation ID.
- **PST-RPL-014** Count rule: a structure row counts while it is `live` and
  not `hidden_by_moderation`. The reply count and the parent's child count go
  down only when a row stops counting, and up when it counts again. The child
  row count never goes down.
  - Each change inserts one `hub_post_count_deltas` row in its own
    transaction: a reply registered, hidden, unhidden, or removed by its
    author, a quote or Repeat received or ended (PST-QTE-005, PST-RPT-007).
    The table has no foreign key, and its key is a UUIDv7 `delta_id`, which is
    not the commit order.
  - The `apply-hub-counts` job (every 15 s; 1 s in CI) takes up to 5,000 rows
    of each delta table in one `DELETE ... RETURNING` of exactly those ids,
    sums them for each post, parent reply, and user, applies each sum with one `UPDATE` or upsert, and
    writes one audit event `hub.counts.applied` with a bounded summary and an
    operation ID, in one commit. It keeps committing while a batch is full and
    its budget (3/4 of the timer) lasts. A sum never takes a count below 0, and
    a parent reply gains only the positive part of the child row sums.
    It locks a post (`KEY SHARE`, `SKIP LOCKED`) before its counter and reply
    rows, as the post's delete does; the deltas of a post being deleted wait for
    a later run.
  - Counts live in `hub_post_counters` (`reply_count`, `quote_count`,
    `repeat_count`) and `hub_user_counters` (`follower_count`); a missing row
    reads 0. `child_count` and `child_row_count` stay on the structure row,
    which only this job updates. A count lags the change by up to 1 minute.
    hub-ui shows reply, quote, and Repeat counts exact below 1,000, then
    compact in the active locale (`1.2K`, `3.4M`).
- **PST-RPL-015** `hub-reply-edited`, `hub-reply-removed`, and
  `hub-reply-moderated` (MOD-PST-004) use aggregate type `hub_reply`, the
  reply ID, and the reply's `version`. The first two share a watermark
  (`Registry.ShareWatermark`); `hub-reply-moderated` has its own. Their origin
  is the reply author, named in the payload field `author_hub_user_did`.
  `hub-post-removed` uses aggregate type `hub_post`, the post ID, and the
  post's `version`. Its origin is the post owner, named in the payload field
  `owner_hub_user_did`.

## Threads

- **PST-THR-001** A thread read is one call to the post owner's tenant. It
  returns structure rows with the reply copy and the author's permanent
  handle.
- **PST-THR-002** Top-level replies list oldest first by
  `hub_post_replies.(created_at, reply_id)`, default limit 20, maximum 50.
  Sub-replies of one reply list the same way, one page at a time. The portal
  shows "Load more" while a next key exists.
- **PST-THR-003** A `live` row shows its words. A `hidden_by_owner` row shows
  its words only to its author, with the label "Hidden by the post author",
  and to the post owner, with the label "Hidden" and Unhide. Others see it
  as PST-THR-004 says. A `hidden_by_moderation` row shows its words only to
  its author, and the post owner cannot change it (MOD-PST-005).
- **PST-THR-004** Any other row shows as a placeholder only when its child row
  count is more than 0. Otherwise the page leaves it out.
- **PST-THR-005** The viewer's tenant filters out replies by users the viewer
  muted (PST-REL-012). A page can be short. The list ends only when the next
  key is absent.
- **PST-THR-006** The portal shows reply words with the handle at once. Then it
  calls `/api/hub/profile/read-cards` for display names and pictures. A card
  that does not arrive leaves the handle only.
- **PST-THR-007** `read-cards` takes 1 to 50 handles. hub-api groups them by
  home tenant and reads each tenant in parallel with a 2-second deadline. It
  lists the handles it could not read as `unavailable`.
- **PST-THR-008** A removed post returns `hub-post-not-found` for the thread.
- **PST-THR-009** A reply link calls `locate-reply`. It returns the reply ID
  and its parent ID, no words. Then the portal lists the top level from the
  parent, or from the reply when it is top-level, with `from_reply_id`. It
  lists the parent's sub-replies from the reply. `from_reply_id` and
  `pagination_key` are exclusive (`validation-failed`). A reply that is not in
  that list returns `hub-reply-not-found`.
- **PST-THR-010** Each reply item carries `blocked_by_author`: the viewer's
  hub-api sets it from the viewer's relationship copies (PST-REL-008).
- **PST-THR-011** `newest_first` lists newest first with the same pages; a key
  of one order is invalid for the other. Not with `from_reply_id`.
- **PST-THR-012** A post card outside the post page shows the 10 newest
  top-level replies when `reply_count` is above 0, each with its 2 newest
  sub-replies (`limit` 10, `newest_first`, `sub_reply_limit` 2). It shows
  them in the list order and never loads a second page. When `reply_count` is
  above the number of replies the card shows, the link "Load more replies"
  with a new-tab icon opens the post page in a new tab. The link shows no
  number: `reply_count` includes replies the viewer cannot see.
- **PST-THR-013** `list-replies` takes `sub_reply_limit`, 0 to 3, default 0,
  only for a top-level list (`validation-failed` naming `sub_reply_limit`
  with `parent_reply_id`). Each top-level item carries `sub_replies`: its
  first sub-replies in the order of the list, at most `sub_reply_limit`,
  omitted when none. Without `newest_first` they are the oldest, oldest
  first. With `newest_first` they are the newest, newest first. They follow
  PST-THR-003, PST-THR-004, PST-THR-005, and PST-THR-010. The post owner's
  tenant reads them in one statement for the whole page (PST-RD-002). The
  viewer's mute filter can leave fewer.
- **PST-THR-014** A reply item with a reply target carries `reply_to_handle`
  (PST-RPL-017). The browser never gets the target author's DID.

## Replies tab

- **PST-TAB-001** A profile's Replies tab reads `hub_reply_texts` in the
  author's tenant: states `live` and `post_removed`, and for the author also
  `hidden` (MOD-PST-006), newest first by `(created_at, reply_id)`, default
  limit 20, maximum 50.
- **PST-TAB-002** A `live` item links to
  `/u/<post owner address>/posts/<post-id>/replies/<reply-id>`. A
  `post_removed` item shows "The post was removed" and no link.
- **PST-TAB-003** The tab never reads post words. A `post_removed` item has
  no `body`.
- **PST-TAB-004** Each item names the post owner. The author sees Remove on
  each item (PST-RPL-011).

## Quotes

- **PST-QTE-001** Every tier creates a quote. A quote counts as a post for
  PST-POS-003. A quote has a body (PST-GEN-003), tags (PST-TAG-001), and
  `allow_replies` (PST-POS-004). A quote is a link to its target; the target
  owner never approves or removes it.
- **PST-QTE-002** A quote target is another user's live timeline post or
  quote post, or a published Opening. A quote of a reply is not allowed. A
  target owned by the quoter returns `hub-post-quote-own-post` (`422`); the
  quoter's hub-api compares the resolved owner DID with its own before any
  mesh call.
- **PST-QTE-003** For a timeline post target, the quoter's tenant reads the
  target from the owner's tenant (`/mesh/posts/read-quote-target`). The owner
  refuses when the target is not live (`hub-post-not-found`) or the owner
  blocked the quoter (`hub-post-quote-refused`, `403`). An unavailable region
  returns `hub-post-unavailable`.
- **PST-QTE-004** The quoter's tenant inserts the quote post, writes the
  audit event, and enqueues `hub-post-quoted` in one transaction.
- **PST-QTE-005** The `hub-post-quoted` receiver records nothing for a target
  that is missing or not live, or whose owner now blocks the quoter.
  Otherwise it inserts the `hub_post_quotes` row and a quote delta of 1
  (PST-RPL-014).
- **PST-QTE-006** Removal of a quote post enqueues `hub-post-unquoted`. The
  receiver deletes the row and records a quote delta of -1 when a row was
  deleted.
- **PST-QTE-007** `hub-post-quoted` and `hub-post-unquoted` use aggregate type
  `hub_post`, the quote post ID, and the quote post's `version`. They share a
  watermark. Their origin is the quoter, so each payload carries
  `quoter_hub_user_did`.
- **PST-QTE-013** A receiver reads the post with a plain `SELECT`
  (`GetHubPostForQuote`) and locks nothing on it: a quote or Repeat changes
  counts only through `hub_post_count_deltas` (PST-RPL-014).
- **PST-QTE-009** An embed reads the target from the owner's tenant
  (`/mesh/posts/read-embeds`), batched by region. A removed or missing target
  returns `unavailable`. The portal shows "This post is not available".
- **PST-QTE-010** An embed shows one level. A quote inside an embed shows as a
  link only. An embed of a muted user's post still shows.
- **PST-QTE-011** For an Opening target, the quoter's tenant reads the
  `PublicOpening`. It must be `published`. The quote enqueues no event. An
  embed of an Opening that is not `published` is `unavailable`.
- **PST-QTE-012** The quote list of a post reads `hub_post_quotes` in the
  target owner's tenant, newest first, default limit 20, maximum 50. Then the
  viewer's tenant reads the quote posts from each quoter's tenant in parallel
  through the fan-out helper (PST-RD-001). The response marks a page
  `partial` when a region did not answer.

## User search

- **PST-SRC-001** `/api/hub/users/search` finds Hub users in one region. It
  takes `region` (a tenant ID), `query`, an optional `limit` (default 20,
  maximum 50), and an optional `pagination_key`. `query` holds 2 to 64
  Unicode code points after trimming. Refuse U+0000 as `validation-failed`.
- **PST-SRC-002** A `region` that is not in the country table
  (`countryTableFile`) returns `validation-failed` naming `region`.
- **PST-SRC-003** The region's tenant matches its `active` Hub users whose
  display name, handle, or active alias contains the query, ignoring case.
  `%`, `_`, and `\` in the query match only themselves. It leaves out the
  viewer.
- **PST-SRC-004** Results list prefix matches first: a display name, handle,
  or active alias that starts with the query. Then they list by lowercased
  display name, then handle. The keyset is (prefix rank, lowercased display
  name, handle). The substring match reads every `hub_users` row of the
  region; no index serves it. A trigram index waits for profiling
  (`docs/todo.md`).
- **PST-SRC-005** For the viewer's own region, hub-api reads its own
  database. For another region, it asks that region through the relay
  (`/mesh/users/search`, peer `/api/mesh/users/search`) with the viewer's DID
  and handle (PST-RD-003) and a 2-second deadline. A region that does not
  answer returns `hub-user-search-unavailable` (`503`). The other region
  checks the viewer as PST-RD-003 does, so a directory outage fails the search
  only when that region has not looked the viewer up. A search of the viewer's
  own region needs no directory.
- **PST-SRC-006** Each result has the handle, the active alias, the display
  name, and the picture URL, and the viewer's relationship to the user from
  the viewer's own tenant: `follow`, `blocked`, `muted`, and
  `blocked_by_them` (PST-REL-009). The mesh response carries each user's DID
  so hub-api can join the relationship rows. The browser never gets a DID.
- **PST-SRC-007** Search across all regions at once is deferred
  (`docs/todo.md`). The global directory keeps no display names.

## Repeats

- **PST-RPT-001** Every tier repeats. A Repeat is a `hub_posts` row with
  `kind` `repeat`, `body` and `tag_oids` `NULL`, `allow_replies` false, and
  the original in the quote target columns with `quote_target_type`
  `timeline_post`. It counts toward PST-POS-003. It is never frozen.
- **PST-RPT-002** The original is a live post or quote post of any Hub user,
  the repeater included. A reply, an Opening, and a Repeat are not originals.
- **PST-RPT-003** `/api/hub/posts/repeat` takes `owner` (an address) and
  `post_id`, and an `Idempotency-Key` as PST-POS-013 says. The repeater's
  hub-api reads the original from its owner's tenant as PST-QTE-003 says, or
  from its own database when it homes the owner. It refuses an original that
  is not live (`hub-post-not-found`) and, for another user's post, a block by
  the owner (`hub-post-repeat-refused`, `403`). An unavailable region returns
  `hub-post-unavailable`. The repeat of an own post reads locally and checks
  no block.
- **PST-RPT-004** A user has at most one live Repeat of a post, kept by a
  partial unique index on (`author_hub_user_did`, `quote_target_id`) where
  `kind` is `repeat` and `state` is `live`. A repeat of a post the caller
  already repeats answers `200` with the existing `repeat_post_id` and writes
  nothing. Otherwise, in one transaction: the insert with the PST-POS-003
  cap count, the audit event `hub.post.repeated`, and `hub-post-repeated`; the
  answer is `201`. A Repeat adds no Timeline entry for the repeater.
- **PST-RPT-005** `/api/hub/posts/undo-repeat` takes the original's
  `post_id`. The repeater's tenant removes the live Repeat as PST-POS-007
  says, audits `hub.post.unrepeated`, and enqueues `hub-post-unrepeated`, in
  one transaction. Without a live Repeat it is a no-op `204`. A new Repeat
  after an undo is a new row.
- **PST-RPT-006** `get`, `get-many`, `edit`, `remove`, `set-replies`, reply,
  quote target, and embed reads treat a Repeat's ID as missing
  (`hub-post-not-found` or `unavailable`). Only undo-repeat removes a Repeat.
- **PST-RPT-007** `hub-post-repeated` and `hub-post-unrepeated` use aggregate
  type `hub_post`, the Repeat's ID, and the Repeat's `version`. They share a
  watermark. Their origin is the repeater, named in the payload field
  `repeater_hub_user_did`. The receivers run in the original owner's tenant
  and read the original without a lock (PST-QTE-013). `hub-post-repeated` records
  nothing when the original is missing or not live, or when its owner now
  blocks a repeater other than the owner. Otherwise it inserts the
  `hub_post_repeats` row and a repeat delta of 1. `hub-post-unrepeated`
  deletes the row and records a repeat delta of -1 when a row was deleted
  (PST-RPL-014).
- **PST-RPT-008** Every post read and embed carries `repeat_count`, which lags
  by up to 1 minute (PST-RPL-014). A `Post`
  carries `viewer_repeated`: the viewer's own tenant holds a live Repeat of it
  by the viewer. No one lists who repeated a post.
- **PST-RPT-009** A live Repeat fans out to the repeater's followers as
  PST-TL-003 says. Its `hub-timeline-post-added` names the repeater as author
  and the Repeat's ID and `created_at` as `post_id` and `post_created_at`,
  and adds `repeat_of`: the original owner's DID, handle, and `country_shard`
  number, and the original's post ID. That number is a third account's: the
  receiver stores it only in the entry, to find the post. An undone Repeat
  stops its fan-out (PST-TL-003); entries it already delivered stay.
- **PST-RPT-010** The receiver of a Repeat's event first applies PST-TL-005
  to the repeater. It then adds nothing when the reader is the original
  owner, when the reader muted or blocked the original owner, when the
  original owner blocked the reader (`blocked_by_remote` on the reader's
  relationship copy), or when the reader's Timeline already holds an entry
  for the original: the post counts as seen. Otherwise it inserts a repeat entry: the original's post ID and
  owner, `entry_at` the Repeat's `created_at`, and the repeater's DID,
  handle, and number. A later Repeat of the same original changes nothing. A
  quote of the original is a new post and arrives as PST-TL-005 says.
- **PST-RPT-011** A direct entry for a post (a fan-out event or the follow
  backfill) replaces a repeat entry for the same post: it clears the
  repeater and sets `entry_at` to the post's `created_at`.
- **PST-RPT-012** A removed original drops out of every Timeline and Posts
  tab at read time (PST-TL-006). Its Repeats stay `live` in the repeaters'
  tenants until undone or purged.
- **PST-RPT-013** `/api/hub/timeline/list` leaves out a repeat entry whose
  original owner the reader muted or blocked, or who blocked the reader
  (`blocked_by_remote`), from the reader's own tenant.
  Each repeat entry's item carries `repeated_by`: the repeater's handle and
  `repeated_at`.
- **PST-RPT-014** `/api/hub/posts/list` lists the owner's live posts,
  quotes, and Repeats by `created_at` (PST-POS-011). The owner's tenant
  answers a Repeat as a reference to its original. The viewer's hub-api reads
  the originals through the fan-out helper (PST-RD-001) and returns each as
  the original `Post` with `repeated_by` the profile owner. It leaves out an
  original that is unavailable, whose owner the viewer muted or blocked, or
  whose owner blocked the viewer. This filter does not apply when the viewer
  is the profile owner: the repeater's own tab lists every live Repeat, so
  they can undo it. The mesh list response carries the owner's permanent
  handle (`owner_handle`), which `repeated_by` names when the viewer reached
  the owner by an alias. A page can be short, and can be empty with a next
  key; the list ends only when the next key is absent.

## Relationships, blocks, and mutes

- **PST-REL-001** For each pair of users (A, B), A's home tenant keeps at most
  one relationship row `hub_relationships` (local A, remote B): `is_follower`
  (B follows A), `is_blocked` (A blocks B), `follower_seq`, and `version`. It
  also keeps at most one relationship copy `hub_relationship_copies` (local A,
  remote B): `follow_state` (`none`, `pending`, `following`, `rejected`),
  `follow_seq`, and `blocked_by_remote`. Each row keeps the remote permanent
  handle and the remote account's `country_shard` number. The key is (local
  DID, remote DID). A relationship row holds number `0` while an unfollow
  arrived before its follow, or after the scrub (PST-REL-015).
- **PST-REL-002** Every change to a relationship row locks that row first, so
  a follow and a block for the same pair serialize in A's tenant.
  Every change a user starts (follow, unfollow, block, unblock, mute) first
  takes an advisory lock for that user, key `hub-follow:` plus the DID, before
  any row lock. It never locks the user's `hub_users` row, which every insert
  that names the user key-shares, so two users who follow each other would
  wait on each other's rows. The lock also serializes one user's follow caps
  (PST-FOL-004), which stay exact under it, and orders the copy and
  relationship row locks of a follow and a block of that user.
- **PST-REL-003** A block is one-way. When A blocks B, B cannot follow A,
  reply to A's posts, reply below A's replies, edit existing replies on A's
  posts or below A's replies, or quote A's posts. B still reads A's posts and
  replies. A may still reply to and quote B.
- **PST-REL-004** A block does not hide B's content from A and does not remove
  existing replies or quotes.
- **PST-REL-005** A block, in one transaction in A's tenant: sets
  `is_blocked`; ends B's follow of A (`is_follower` false, follower count
  down by 1 when it was true); adds 1 to `version`; enqueues
  `hub-relationship-changed` to B; ends A's follow of B as an unfollow does
  (PST-FOL-008); audits.
- **PST-REL-006** The `hub-relationship-changed` receiver in B's tenant
  locks the copy (local B, remote A) and upserts it. On a block it sets
  `blocked_by_remote`. The payload's `follower_seq` F is A's sequence for B
  at block time. A `pending` or `following` copy with `follow_seq` at or below
  F was accepted before the block: the receiver sets `follow_state`
  `rejected`, deletes A's Timeline entries in B's Timeline, raises
  `follow_seq` by 1, and sends `hub-follow-ended` to A with that sequence. An
  active copy with `follow_seq` above F stays. A `following` one was accepted
  after an unblock that undid this block. A `pending` one is not judged yet,
  and A judges it when the command arrives. A redundant ended event is a no-op
  at A (PST-FOL-009). On an unblock it clears
  `blocked_by_remote` and sets `rejected` to `none`. The event carries A's
  `follower_seq` for B, because a newer event can overtake an older one and
  the older one is then dropped. A `pending` or `following` copy with
  `follow_seq` at or below the payload's `follower_seq` becomes `none` on an
  unblock, and the receiver deletes A's Timeline entries. An unblock never
  follows, so the event carries no `is_follower`. The event uses aggregate
  type `hub_relationship`, the aggregate ID A's DID, and the row's `version`.
  Its origin is A, named in the payload field `owner_hub_user_did`.
- **PST-REL-007** An unblock clears `is_blocked`, adds 1 to `version`,
  enqueues `hub-relationship-changed`, and audits. It restores no follow.
- **PST-REL-008** Screens read block state from the viewer's own tenant: its
  relationship rows (the viewer blocked the other user) and its copies (the
  other user blocked the viewer). The authority still decides every write.
  `blocked_by_owner` on a post and `blocked_by_author` on a reply come from
  the viewer's copies.
- **PST-REL-009** `/api/hub/relationships/state` returns, for one other user,
  `follow` (`none`, `pending`, `following`; `rejected` reads as `none`),
  `blocked`, `muted`, and `blocked_by_them`, from the caller's tenant only.
- **PST-REL-010** A Hub user blocks or mutes another Hub user by address. A
  Hub user cannot block, mute, or follow themselves (`validation-failed`). A
  repeat block or mute is a no-op `204`. Unblock and unmute first find the
  row by its stored handle. Only an alias or an unknown handle goes to the
  directory.
- **PST-REL-011** Block and mute lists show newest first, default limit 20,
  maximum 50, with the other user's handle. Cards come from `read-cards`.
- **PST-REL-012** A mute is one-way and stays in the muter's tenant. When A
  mutes B, A's tenant filters out B's replies and quote posts from every
  thread and quote list A reads. B's profile Posts and Replies tabs show
  "You muted this user" to A and no items. A mute also ends A's follow of B
  (PST-FOL-008) in the same transaction.
- **PST-REL-013** Neither user is told about a mute. A blocked user is told
  on the screens of PST-UI-012.

- **PST-REL-014** `hub_relationships` and `hub_relationship_copies` keep
  `updated_at`, set by a trigger on every change.
- **PST-REL-015** The daily `reap-hub-relationships` job removes what a
  tenant keeps about another user's follow and block state once a pair has
  been idle for 30 days. That is the life of a follow command.
  - The job deletes a copy with `follow_state` `none` or `rejected` and
    `blocked_by_remote` false.
  - The job keeps the copy while an outbox event `hub-follow-ended` for the
    pair is undelivered and not failed.
  - The job keeps the copy while a `hub-follow-set` operation for the pair is
    pending, or expired less than a day ago. An attempt that began before
    the expiry may still answer.
  - The job clears `remote_handle` and `remote_country_shard_id` of a
    relationship row with `is_follower` and `is_blocked` false. The row keeps
    its DID, `follower_seq`, and `version`. The job never deletes a
    relationship row.
  - The other tenant keeps two event watermarks that are never pruned:
    `hub-follow-ended` for `follower_seq`, and `hub-relationship-changed`
    for `version`. A new row would restart both counters. The watermarks
    would then drop the next unfollow or block as superseded.
  - An outbox event never expires. A copy deleted before its
    `hub-follow-ended` event arrives would restart `follow_seq`. A new
    follow with the same sequence would show `following`, and the late event
    would end it at the authority. The two keep rules above prevent this.
  - Once no such event or operation is open, a restart is safe. The
    `hub-timeline-post-added` watermark is keyed by author, post, and
    `country_shard`, not by the copy.
  - The job changes at most 1,000 rows of one table in each commit and
    audits each commit.
  - A reaped copy sends `follow_seq` 1 and gets `following` false with the
    authority's `follower_seq`. Settle stores it (PST-FOL-006). The next
    attempt follows.

## Follows

- **PST-FOL-001** Every tier follows and is followed. A Hub user follows
  another Hub user by address with `/api/hub/follows/follow`, which takes an
  `Idempotency-Key`. A repeat follow of a user already followed or pending is
  a no-op `204`.
- **PST-FOL-002** A follow is the command `hub-follow-set` with the follower
  as initiator and the followed user as authority. The payload has the
  follower's DID, handle, and `country_shard` number, the followed user's
  DID, and `follow_seq`.
- **PST-FOL-003** The follower's hub-api reads the copy's `follow_seq` and
  sends `follow_seq + 1`. The `Prepare` hook locks the copy. It sends
  nothing when the copy is already `pending` or `following`: the request ends
  `204` with no command and no `hub_follow_log` row. It returns
  `hub-follow-conflict` (`409`) when `follow_seq` changed. The handler retries
  the whole request up to 3 times before it answers that problem. A result
  with `following` false is also a conflict (PST-FOL-005); each attempt after
  the first uses an idempotency key derived from the request's key.
- **PST-FOL-004** The `Prepare` hook, in order: refuses when the follower
  blocks the followed user (`hub-follow-blocked-by-you`, `409`); refuses at
  5,000 copies in `pending` or `following`, or at 200 rows in
  `hub_follow_log` in the rolling 24 hours (`hub-follow-limit-reached`,
  `429`, with the member `limit` set to `following` or `daily`); deletes a
  mute of the followed user; sets the copy to `pending` with the new
  `follow_seq`; inserts a `hub_follow_log` row; audits. Only follows count
  toward the 200.
- **PST-FOL-005** The authority handler locks the relationship row. A
  `follow_seq` at or below `follower_seq` answers success without a change.
  A row with `is_blocked` rejects with `hub-follow-refused` (`403`).
  Otherwise it sets `is_follower`, `followed_at`, and `follower_seq`, records
  a follower delta of 1 when `is_follower` was false (PST-FOL-010), audits, and answers the
  followed user's latest 20 live posts and quote posts as (post ID,
  `created_at`) and `follower_seq`. It never answers a Repeat. A `follow_seq` at or below `follower_seq`
  from a user who is not a follower answers `following` false.
- **PST-FOL-006** The `Settle` hook changes the copy only when it is still
  `pending` with the payload's `follow_seq`: success sets `following` and
  inserts the answered posts as Timeline entries; `hub-follow-refused` sets
  `rejected`; any other failure or an abandon sets `none`. Settle raises
  `follow_seq` to the answered `follower_seq` when that is higher. Settle never sets
  `blocked_by_remote`: only the versioned `hub-relationship-changed` event
  does (PST-REL-006). A settle that ends in `none` or `rejected` deletes that
  user's Timeline entries (PST-TL-007).
- **PST-FOL-007** An unfollow is local and cannot be refused. In one
  transaction the follower's tenant sets the copy to `none` and adds 1 to
  `follow_seq`, deletes that user's Timeline entries in the follower's
  Timeline, enqueues `hub-follow-ended` to the followed user, and audits. A
  copy already `none` or `rejected` is a no-op `204`.
- **PST-FOL-008** Block (PST-REL-005) and mute (PST-REL-012) end the actor's
  own follow by PST-FOL-007 in their own transaction.
- **PST-FOL-009** The `hub-follow-ended` receiver locks the relationship row.
  When the payload `follow_seq` is above `follower_seq`, it clears
  `is_follower`, sets `follower_seq`, and records a follower delta of -1 when
  `is_follower` was true (PST-FOL-010). The event uses aggregate type `hub_follow`, the
  aggregate ID the follower's DID, and the version `follow_seq`. Its origin
  is the follower, named in the payload field `follower_hub_user_did`.
- **PST-FOL-010** The followed user's tenant inserts one
  `hub_user_count_deltas` row (follower 1 or -1) in the same transaction as the
  `is_follower` change, and the `apply-hub-counts` job applies it to
  `hub_user_counters.follower_count` (PST-RPL-014). The count lags by up to
  1 minute. `hub_users` has no count column and no follow updates it.
- **PST-FOL-011** No one reads a followers list. `profile/read` returns
  `follower_range` from the profile's home tenant, read from `hub_user_counters`
  (a missing row is `none`), up to 1 minute late: `none` (0), `1-9`,
  `10-99`, `100-999`, `1000-9999`, `10000-99999`, `100000+`. It never returns
  the number.
- **PST-FOL-012** `/api/hub/follows/list` returns only the caller's copies in
  `pending` or `following`, newest first by `(followed_at, remote DID)`,
  default limit 20, maximum 50, with the handle, the state, and
  `followed_at`, and `following_count`. No other user reads them.
- **PST-FOL-013** `hub_follow_log` rows older than 24 hours are deleted by
  the `trim-hub-timelines` job (PST-TL-008).
- **PST-FOL-014** The `reap-hub-pending-follows` job ends a copy still
  `pending` 30 days after `followed_at` (the life of the command's operation)
  as PST-FOL-007 does: `none`, `follow_seq` plus 1, delete the user's Timeline
  entries, enqueue `hub-follow-ended`. It commits once for each copy and
  audits `hub.follow.expired` with the worker as actor. A copy that moved on
  changes nothing.

## Timeline

- **PST-TL-001** The Timeline lists the reader's own live posts and quotes,
  those of the users the reader follows, and the originals those users
  repeated (PST-RPT-010), newest first by `(entry_at, post_id)`, default
  limit 20, maximum 50. No replies. A direct entry's `entry_at` is the post's
  `created_at`; a repeat entry's is the Repeat's `created_at`.
- **PST-TL-002** `create` and `create-quote` insert the author's own Timeline
  entry in the post's transaction.
- **PST-TL-003** A new live post, quote, or Repeat inserts its
  `hub_post_fanouts` row (`post_id`, `created_at`) in the statement that
  creates it. The `fan-out-hub-posts` job runs every minute and keeps
  committing while rows are pending and its time budget (3/4 of the timer)
  lasts. Each page takes the oldest 50 pending rows and the newest 50 of the
  rest, so one account's backlog cannot hold back the newer posts of other
  authors, and the job finishes a page before it checks the budget. Each post
  has a transaction of its own, which claims its row with `SKIP LOCKED`; a
  post that fails stays pending and the others continue. For each live post it
  reads the distinct
  `remote_country_shard_id` of the author's `hub_relationships` rows with
  `is_follower` (a skip scan over `hub_relationships_followers_idx`, so the
  cost follows the number of numbers, not of followers), inserts the entries
  of the author's own number as PST-TL-005 does, enqueues one
  `hub-timeline-post-added` event for each other number, deletes the post's
  row, and audits it, all in that commit. An `unpublished` or `hidden` post
  counts as live here (ART-PUB-007, MOD-PST-001). Any other post deletes the row
  without enqueuing. The job locks only `hub_post_fanouts` rows and
  reads `hub_posts` without a lock, so it never blocks a reply or a removal.
  - The authority stores `remote_country_shard_id` from the number of the
    sender of each `hub-follow-set` command: its own row for a local sender,
    the answer of `resolve-principal` before the transaction for another. A
    follower keeps the number while the number moves between tenants, and the
    relay finds the tenant at each attempt. A number that no tenant holds
    leaves its event retrying at the 5-minute backoff.
- **PST-TL-004** `hub-timeline-post-added` carries the author's DID, handle,
  and `country_shard` number, the post ID, `post_created_at`, and for a
  Repeat `repeat_of`
  (PST-RPT-009). It uses aggregate type `hub_post`, the post ID, and the
  post's `version`. Its destination is a `country_shard`, not a principal:
  the receiver accepts it only when it holds the number, and its watermark is
  one row for the author, the post, and the number (federation.md). Its origin
  is the author, named in the payload field `author_hub_user_did`.
- **PST-TL-005** The receiver applies an event in the transaction of its
  inbox receipt. In one `INSERT ... SELECT` it inserts the entry for every
  reader of the number whose `hub_relationship_copies` row for the author is
  `following` or `pending`, found by `hub_relationship_copies_author_idx`. A
  `pending` copy gets the entry because the receiver fills every pending or
  following copy of the number: a post that arrives while the copy is
  `pending` was made after the accept and before the settle (PST-FOL-006), or
  the follow is still in flight. The statement share-locks the copies it reads, so an
  unfollow or block that commits first leaves its reader out and one that
  waits deletes the entry after (PST-TL-007). A second delivery of the event
  is a `duplicate` and a second event for the same post is `superseded`. A
  direct entry replaces a repeat entry for the same post (PST-RPT-011). It,
  the follow settle, own-post inserts, and Repeat receivers never trim: a
  Timeline can hold more than 1,000 entries until the `trim-hub-timelines`
  job runs (PST-TL-008). The statement is not batched: with 100,000 readers
  of one author in one `country_shard` it takes about 1.5 s
  (`EXPLAIN ANALYZE` on a scratch database, index scan), so the 30 s
  statement timeout allows about 1.5 million. The fan-out runs it for the
  author's own number in the post's commit, which holds the share locks until
  it ends. It locks the copies before the entries, as an unfollow and a block
  do. Batch it through a local queue before one number can hold that many
  readers of one author.
- **PST-TL-006** `/api/hub/timeline/list` reads the reader's entries, then
  reads the posts from each author's tenant in parallel through the fan-out
  helper (PST-RD-001) with `/mesh/posts/get-many`. A post that is removed or
  in a region that does not answer is left out with no notice. A page can be
  short; the list ends only when the next key is absent. The response has no
  `following_count`; hub-ui reads the count from `follows/list` only.
- **PST-TL-007** Unfollow, block, the block receiver, a settle that ends the
  follow, and the pending-follow reaper delete the entries that came through
  the other user from the reader's Timeline: direct entries of that author and
  repeat entries of that repeater (PST-FOL-007, PST-REL-006). A repeat entry
  of the other user's post that a third user repeated stays.
- **PST-TL-008** The hourly `trim-hub-timelines` job deletes entries with
  `entry_at` more than 90 days old, each Timeline's entries beyond its newest
  1,000 by `(entry_at, post_id)`, and `hub_follow_log` rows more than 24 hours
  old, at most 1,000 rows of one table in each commit, and audits each
  commit. It finds the over-limit readers of all numbers with one ordered
  grouped count over an index, 100 readers at a time. A run continues until no
  due row and no over-limit reader is left. A number that fails waits for the
  next run; the others continue.
- **PST-TL-009** Fan-out sends one event for each post and `country_shard`,
  not for each follower, and none for the author's own number (CS-MSG-006). A
  new post reaches every follower's Timeline within 2 minutes at p99 while the
  tenants are healthy: at most the 1-minute job timer
  (`fanOutHubPostsTimer`), the 5-second deliverer timer in production
  (`deliverFederationEventsTimer`), and one relay call and one statement per
  number. A tenant that is down delays only the readers of its numbers; their
  events retry (federation.md). A shared stream for very large accounts is deferred
  (`docs/todo.md`).

## Reads

- **PST-RD-001** `backend/internal/fanout` sends reads to regions in parallel
  with a 2-second deadline for each region. It returns partial results. It
  re-resolves `not-homed` principals once and reads again, one call for each
  tenant. A stored `country_shard` number is turned into its tenant at read
  time; an owner whose number the copy of the table does not hold is resolved
  through the directory the same way.
- **PST-RD-002** A batch read reads each table once for all its items, never
  once per item. One item that cannot be read leaves only that item
  unavailable. The relay answers `unavailable` for the posts of an owner it
  could not resolve or whose region did not answer, within 1.8 seconds so
  hub-api's 2-second deadline still holds. Callers treat it like an
  unreachable region: the Timeline leaves the post out; the quote list sets
  `partial`. The relay reads the posts and embeds of users its own tenant
  homes from its own database first, and asks the directory only about the
  other owners, so a directory outage leaves the reader's own posts and those
  of same-region authors readable.
- **PST-RD-003** Every mesh read carries the viewer's DID and handle. The
  serving tenant verifies by the DID that the calling tenant homes the viewer
  (`federation.md`, "Reads and privacy").
- **PST-RD-004** A single-target remote read that fails returns
  `hub-post-unavailable`. Never fall back to a local copy.

## Retention

- **PST-RET-001** The daily `purge-hub-posts` job works on rows whose
  `created_at` is more than 5 years old, by the database clock. In order: it
  deletes post revisions; it retires live and hidden posts as a removal does
  (PST-POS-007) and enqueues `hub-post-unquoted` for each timeline quote and
  `hub-post-unrepeated` for each Repeat; it
  deletes posts whose cleanup is done (PST-RPL-013); it deletes reply
  revisions and reply texts. Each commit changes at most 1,000 rows of one
  table and writes one audit event.

## Hub portal

| Route | Click path from Home | Shows and does |
| --- | --- | --- |
| `/timeline` | Sidebar "Posts", then "Timeline" | The composer on Silver+ or the upgrade prompt below Silver, the feed with Load more, repeat entries headed by the repeater's name, the re-share menu on each post, each card's reply preview with Reply on every reply and the card's reply box, and an empty state |
| `/following` | Sidebar "Posts", then "Following" | User search with a region select and Follow, Unfollow, and the PST-UI-011 to PST-UI-013 states on each result, with Load more; then the users the caller follows with Unfollow and Load more (PST-UI-033) |
| `/u/:address` | Own: Home "View as others see it". Another user: the author link on a post, reply, quote, blocks list row, or Following page row | The follower range. For another user: Follow or Unfollow and a menu with Block, Unblock, Mute, Unmute. Tabs Profile, Posts, Replies, kept in `?tab=`, and for the owner Following (the users the caller follows with Unfollow and Load more). The owner on Silver+ gets a composer on Posts. |
| `/u/:address/posts/:postId` | Sidebar "Timeline", then a post's new-tab icon, which opens a new tab | A breadcrumb to Timeline and no level-1 heading, the post with its tags and embed, the author's actions menu (Edit, Turn on or off replies, Remove), the reply composer under the post, tabs "Replies (n)" and "Quotes (n)", kept in `?tab=`: replies with Load more, the first 3 sub-replies of each reply open, Reply on every reply, and Hide and Unhide for the owner; quote posts with Load more and a partial-page notice |
| `/u/:address/posts/:postId/replies/:replyId` | Home "View as others see it", the Replies tab, then a reply | The thread from the reply (PST-THR-009), scrolled to it, with the reply highlighted and a "Show all replies" link |
| `/settings/blocks` | Sidebar "Posts", then "Blocks and mutes" | Blocked and muted users with Unblock and Unmute |
| `/org/:domain/openings/:number` | Home ideal-job match or sidebar "Openings", then an Opening | A Quote button that opens the quote composer |

The menu of another user's post or reply holds Report, and a profile's user
menu adds it ([`moderation.md`](moderation.md), MOD-UI-001). The author's own
hidden post or reply shows the "Hidden by Vetchium" label, offers Remove, and
takes no Edit, reply, or re-share (MOD-UI-002).

- **PST-UI-001** An alias in a post URL redirects to the handle URL.
- **PST-UI-002** Show "edited" when `edited` is true.
- **PST-UI-003** A partial page shows "Some items are not available now. Try
  again later." The Timeline never shows it (PST-TL-006).
- **PST-UI-004** A Hub user below Silver sees an upgrade prompt in place of the
  composer on their own Posts tab and on Timeline.
- **PST-UI-005** Edit controls show only inside the 30-minute window. A
  frozen top-level post (PST-POS-008) shows no Edit. The edit form changes
  the words and the tags.
- **PST-UI-006** The composer and the quote dialog have the words, a tag
  picker with at most 3 catalog tags, and an "Allow replies" switch that is
  on. They have no policy selects.
- **PST-UI-007** A reply that stays `202` after the polls shows that the post
  author's region has not answered. The composer keeps the words and the key,
  so Reply again replays.
- **PST-UI-008** The sidebar group "Posts" holds "Timeline", "Following",
  and "Blocks and mutes", in that order. "Timeline" opens `/timeline`. The
  sidebar selects it on the signed-in user's own profile and post pages, and
  selects nothing on another user's pages.
- **PST-UI-009** The author's post actions menu has "Turn off replies" or
  "Turn on replies", which saves at once and says what happened. With replies
  off, everyone but the author sees "The author turned off replies" in place
  of the reply composers; existing replies stay. The author keeps every reply
  control and sees "You turned off replies. Only you can reply." in their
  place.
- **PST-UI-010** The Quote button shows only on another user's post when
  `blocked_by_owner` is false.
- **PST-UI-011** The profile of another user shows Follow when `follow` is
  `none`, "Follow pending" with Unfollow when `pending`, and Unfollow when
  `following`. A `202` follow shows "Follow pending". "Follow pending" has the
  secondary text "Your follow completes when @x's region answers." on the
  profile and in the Following tab. The relationship state reads again every
  5 seconds for the first minute after the follow became pending, every 30
  seconds for the next four minutes, then no more. Each new pending follow
  starts its own minute. A muted user's profile shows a "Muted" tag next to the follow
  control. Follow on a muted user opens a dialog that says Follow also
  unmutes.
- **PST-UI-012** When `blocked_by_them` is true, the profile shows "You can't
  follow, reply to, or quote this user" in place of Follow. The post page
  shows the same text in place of the reply composer, and the thread shows
  it in place of a sub-reply composer and Edit below a reply whose author
  blocked the viewer.
- **PST-UI-013** When `blocked` is true, Follow is disabled with "You blocked
  this user. Unblock to follow." beside it and an Unblock button.
- **PST-UI-014** The Block dialog says the block ends follows both ways. The
  Mute action asks first when the caller follows the user and says the mute
  ends the follow.
- **PST-UI-015** The profile shows the follower range under the name, as
  "No followers", "1–9 followers", and so on. Only the own profile and
  Timeline show the following count.
- **PST-UI-016** The Timeline empty state says "Follow people to see their
  posts here" and, on Silver+, points to the composer.
- **PST-UI-017** A link that opens a page at another path scrolls to the top.
  Back and Forward, and a change of the query string, keep the position.
- **PST-UI-018** The follow `Idempotency-Key` lasts until the follow succeeds
  or ends in a definite failure (`hub-follow-refused`,
  `hub-follow-blocked-by-you`, `hub-follow-limit-reached`,
  `hub-follow-conflict`), then rotates. A network error keeps it. The limit
  message names 5,000 users followed or 200 follows in 24 hours, by the
  problem's `limit`.
- **PST-UI-019** The re-share icon on a post card opens a menu: "Repeat", or
  "Undo repeat" when `viewer_repeated` is true, and "Quote". Repeat and Undo
  repeat save at once and say what happened. Quote opens the quote dialog and
  is disabled on the viewer's own post with the PST-UI-010 reason. When
  `blocked_by_owner` is true the icon is disabled with the PST-UI-012 text,
  except when `viewer_repeated` is true: the icon stays enabled and the menu
  offers only "Undo repeat". An embed has no icon.
- **PST-UI-020** An item with `repeated_by` shows "<name> repeated" above the
  original, linking to the repeater's profile, or "You repeated" for the
  viewer's own Repeat. The name is the display name from `read-cards`, or
  the handle until the card arrives (PST-THR-006).
- **PST-UI-021** One number beside the re-share icon is the repeat count plus
  the quote count, hidden at 0. No separate repeat or quote count shows. The
  reply and re-share numbers are plain text: a post's new-tab icon opens the
  post page, which lists both. The viewer's own Repeat or Undo repeat
  changes the number at once, for as long as that post card stays on screen
  and the server answers the old repeat count. The next screen reads the
  server again.
- **PST-UI-022** While `viewer_repeated` is true the re-share icon is filled
  green and its label and tooltip say the viewer repeated the post.
- **PST-UI-023** A click anywhere on a quoted post opens the original in the
  same tab. The quote dialog's preview does not. A quote inside it shows
  "Quotes a post by <name>" and the link "Open it". An unavailable quoted
  post adds "It was removed, or its region did not answer. Try again
  later."
- **PST-UI-024** Every reply and sub-reply, on a post card and on the post
  page, shows Reply while the viewer may reply (PST-RPL-003, PST-UI-012).
  Reply opens the reply form under that item, on the same page. Reply on a
  sub-reply sends `parent_reply_id` of its parent and `reply_to_reply_id` of
  the sub-reply.
- **PST-UI-025** The form's context line names who the reply answers:
  "Replying to <name>", or "Adding to your reply" under the viewer's own
  reply. A reply item with `reply_to_handle` shows "Replying to <name>", or
  "Replying to you" when the handle is the viewer's. A reply whose author is
  its target's author shows no such line. Names come from `read-cards`
  (PST-THR-006).
- **PST-UI-026** A reply by the post owner shows the tag "Author".
- **PST-UI-027** A post card has a one-line reply box under its replies while
  the viewer may reply. It shows "Reply to <name>", or "Add to your post" on
  the viewer's own post. A click, or a key press while it has focus, grows it
  into the reply form; the reply icon does the same. An empty form shrinks
  back when focus leaves it.
- **PST-UI-028** The post page lists the first 3 sub-replies of each reply
  (`sub_reply_limit` 3). "Show N more replies" lists every sub-reply of that
  reply with Load more, where N is `child_count` less the shown ones.
- **PST-UI-029** A reply's time on the post page links to its reply link
  (PST-TAB-002 path), as on a post card.
- **PST-UI-030** A reply the viewer posts shows at once below the item they
  answered, on a post card and on the post page, until a list that holds it
  replaces it. A reply posted from the post page composer shows "Reply
  posted" with a link to its reply link. The post page composer uses the
  card box's label (PST-UI-027).
- **PST-UI-031** A post's time is plain text on every post card and quoted
  post, never a link. A small new-tab icon link beside the time opens the
  post page in a new tab (`target="_blank"`, `rel="opener"`, so the new tab
  gets a copy of session storage and keeps a sign-in without "Remember me").
  Its accessible name and tooltip say "Open the post in a new tab". It is
  the only link to the post page on a card. The post page's own post and the
  quote dialog's preview show no icon. A repeat entry's icon opens the
  original. Reply times keep their links (PST-UI-029).
- **PST-UI-032** A reply's and a sub-reply's author name uses the small font
  size (`fontSizeSM`), below the post author's name, on a post card and on
  the post page.
- **PST-UI-033** `/following` has the title "Following", one sentence, a
  search card, then the following list with `following_count`.
  - The search card has a region select and a search box. The select lists
    the regions of the region table by hosting country (`ui.md`) and starts
    on the session's region. The search box searches from the second
    character, and keeps the region and the words in `?region=` and `?q=`.
  - With fewer than 2 characters, the card shows "Type at least 2
    characters". No results shows "No users match". A
    `hub-user-search-unavailable` answer shows "This region did not answer.
    Try again later."
  - Each result shows the picture, the display name, and the address,
    linking to the profile, and the follow control of PST-UI-011 to
    PST-UI-013 from the result's relationship fields.
  - A follow or an unfollow from a result changes that result's control at
    once and refreshes the following list.
  - The following list is the profile's Following tab, which stays on the
    owner's profile.
- **PST-UI-034** On `/timeline`, `j` and `k` move the focus to the next and the
  previous post card and scroll it into view (`ItemList` in hub-ui). Without a
  focused card in view, the move starts from what the window shows. The keys do
  nothing at the ends of the loaded list, with Ctrl, Alt, or Meta, in a field,
  or while a dialog or a menu is open.
