# Repeat build brief

## Summary

A Hub user on any tier opens the re-share icon on a post or quote post and
picks Repeat (new) or Quote (today's composer). A Repeat has no words: it is a
`hub_posts` row of `kind` `repeat` in the repeater's tenant that fans out to
the repeater's followers like a post. A follower's Timeline shows the original
post, headed "Repeated by @b", at the repeat time. A follower who already has
the post in their Timeline (their own post, from following the author, or from
an earlier Repeat) gets nothing new; a Quote of it still shows, because a quote
is a new post. The repeater can undo a Repeat. The change touches the Hub
portal, hub-api, mesh-api, and workers; the Orgs and Admin portals are
unchanged. Left out: notifications, Repeats of Openings or replies, a list of
who repeated a post, and repeat counts in search or ranking.

## Questions and answers

1. Summary: confirmed.
2. When is a post "already seen"? When the reader's Timeline holds an entry
   for it now (own post, a direct follow entry, or an earlier Repeat). No view
   tracking. After the 90-day trim or the 1,000-entry cap drops the entry, a
   later Repeat can show the post again.
3. Undo: it stops new deliveries only. Timeline entries already delivered
   stay. Undo removes the Repeat from the repeater's profile and lowers the
   count.
4. Who repeated: the count only, no list page.
5. Filters: a Repeat never enters, and the Timeline read leaves out, the
   original of an owner the reader muted or blocked.
6. Profile: Repeats appear in the repeater's Posts tab, mixed with posts and
   quotes by repeat time.
7. Repeater's own Timeline: no entry.
8. Targets: any user's live post or quote post, including the repeater's
   own.

Stated defaults, confirmed with the surface:

- A Repeat counts toward the 100 posts in 24 hours.
- One live Repeat per user per post. Repeating again answers `200` with the
  existing ID. A Repeat after an undo is a new row.
- On a repeat item, the re-share icon acts on the original.
- When several followed users repeat one post, only the first shows. Later
  Repeats change nothing.
- A direct entry replaces a repeat entry for the same post.
- Unfollow, block, the block receiver, a failed settle, and the
  pending-follow reaper delete direct entries of that author and repeat
  entries of that repeater. A third user's Repeat of that author's post
  stays.
- A removed original drops out of Timelines and Posts tabs at read time.
- If the owner blocks the repeater later, the existing Repeat stays.
- No notifications. Retention is 5 years, as for posts. Timeline trim and
  the cap use `entry_at`.

## API

| Operation | API | Who | Request | Success | Problems |
| --- | --- | --- | --- | --- | --- |
| `POST /api/hub/posts/repeat` | hub-api | Any Hub user; for another user's post, the owner has not blocked them | `owner` (address), `post_id`, header `Idempotency-Key` | `201 {repeat_post_id}`; `200` with the existing ID | `validation-failed`, `idempotency-key-conflict`, `hub-post-not-found`, `hub-post-repeat-refused` (403), `hub-post-limit-reached` (429), `hub-post-unavailable` (503) |
| `POST /api/hub/posts/undo-repeat` | hub-api | The repeater | `post_id` of the original | `204`, also with no live Repeat | `validation-failed` |
| `posts/get`, `posts/list`, `timeline/list`, `list-quotes`, `create-quote` | hub-api | As today | As today | `EmbeddedPost.repeat_count`; `Post.viewer_repeated`; `Post.repeated_by` (`handle`, `repeated_at`) on Timeline and Posts-tab repeat items | As today |
| `/mesh/posts/read-quote-target` | mesh-api | Repeater's tenant | As today | Reused for Repeat targets | As today |
| `/mesh/posts/list` | mesh-api | Viewer's tenant | As today | `items`: posts and Repeat references | As today |
| Events `hub-post-repeated`, `hub-post-unrepeated` | workers | Repeater's tenant to the original owner's tenant | — | — | — |
| Event `hub-timeline-post-added` | workers | Repeater's tenant to each follower | Adds optional `repeat_of` | — | — |

## UI

| Portal | Route | Click path from Home | Shows and does | Who |
| --- | --- | --- | --- | --- |
| Hub | `/timeline` | Sidebar "Posts", then "Timeline", then a post's re-share icon | Menu: Repeat or Undo repeat, and Quote. Repeat items are headed "Repeated by @handle". The repeat count shows as text. | Any Hub user |
| Hub | `/u/:address?tab=posts` | Own profile: Home "View as others see it", then the Posts tab. Another user: the author link on a post, then the Posts tab. | Repeats mixed in by repeat time under "Repeated by @handle", or "You repeated" on your own profile; the same menu | Any Hub user |
| Hub | `/u/:address/posts/:postId` | Sidebar "Posts", then "Timeline", then a post's time | The same menu and count | Any Hub user |
| Hub | `/u/:address/posts/:postId/quotes` | Sidebar "Posts", then "Timeline", then a post's quote count | The same menu on each quote | Any Hub user |

## Out of scope

- Notifications of Repeats.
- A list of the users who repeated a post.
- Repeats of Openings, replies, or Repeats.
- View tracking for "seen".
- Repeat counts in search, ranking, or follow suggestions.
- The demo video (`video-demos/`).
