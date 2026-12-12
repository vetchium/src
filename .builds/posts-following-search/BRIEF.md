# Post cards, reply previews, and the Following page

## Summary

Hub users on the Timeline, profile Posts tabs, and post pages get quieter post
cards: a post's time is plain text with a new-tab icon beside it, the quoted
post loses its "Open original post" link, and reply author names are smaller
than the post author's name. A post card previews the 10 newest top-level
replies, each with its 2 newest sub-replies; a post with more replies offers
"Load more replies", which opens the post page in a new tab, where replies and
quotes page with Load more. The sidebar "Posts" group gains "Following": the
users the caller follows, and a search for Hub users in one chosen region by
name, handle, or alias, with Follow and Unfollow on each result. Only the Hub
portal, hub-api, and mesh-api change. Search across all regions at once is out
of scope (`docs/todo.md`).

## Questions and answers

1. Pagination for posts with thousands of replies or millions of quotes?
   Answer: show long reply threads only on the post page. The card gets a
   "Load more" link with a new-tab icon that opens the post page in a new
   tab, where Load more pages through the replies. The post page keeps Load
   more for replies, sub-replies, and quotes.
2. Do reply times change like post times? Answer: posts only (post cards and
   quoted posts). Reply times keep their links.
3. User search scope? Answer: the global directory keeps handles but not
   display names, so search one region at a time with a region filter. Add a
   `docs/todo.md` item for search across all regions.
4. Timeline reply preview? Answer: up to 10 newest top-level replies per
   post, each with at most 2 newest sub-replies.

## API

| Operation | Portal API | Relationship | Request | Success | Problems |
| --- | --- | --- | --- | --- | --- |
| `POST /api/hub/posts/list-replies` (changed) | hub-api | Any signed-in Hub user | `newest_first` with `sub_reply_limit` now returns the newest sub-replies, newest first | `200` `ListRepliesResponse` | unchanged |
| `POST /api/hub/users/search` (new) | hub-api | Any signed-in Hub user | `region`, `query`, `limit?`, `pagination_key?` | `200` `SearchUsersResponse` | `validation-failed`, `invalid-pagination-key`, `hub-user-search-unavailable` (`503`), `401` |
| `POST /mesh/users/search` (new) | mesh-api relay | Local hub-api relay credential | `tenant`, `search` | `200` peer response | relay problems |
| `POST /api/mesh/users/search` (new) | mesh-api peer | Peer tenant homing the viewer | viewer DID and handle, `query`, `limit`, `after?` | `200` matches with DIDs | `validation-failed`, viewer-homing refusal |

## UI

| Portal | Route | Click path from Home | Shows and does | Who |
| --- | --- | --- | --- | --- |
| Hub | `/timeline` | Sidebar "Posts", then "Timeline" | Post times as plain text with a new-tab icon, no "Open original post", smaller reply names, 10 replies with 2 sub-replies each, "Load more replies" opening the post page in a new tab | Every Hub user |
| Hub | `/u/:address/posts/:postId` | Sidebar "Posts", "Timeline", then a post's new-tab icon (new tab) | Load more for replies, sub-replies, and quotes; smaller reply names; no icon on the page's own post | Every Hub user |
| Hub | `/following` | Sidebar "Posts", then "Following" | Region select, search box, results with follow controls and Load more; the following list with Unfollow and Load more | Every Hub user |

## Out of scope

- Search across all regions at once (`docs/todo.md`).
- Follow suggestions.
- Changes to reply times, reply links, or the reply link page.
- `video-demos/`.
