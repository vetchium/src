# T17 Hub API: Serve the Timeline

## Requirements

PST-TL-001, PST-TL-006, PST-RD-001 to PST-RD-003, PST-POS-009,
PST-REL-008

## Guides

`agent-guides/backend.md`, `agent-guides/go.md`, `agent-guides/federation.md`,
`agent-guides/posts.md`

## Exemplars

- `backend/handlers/hub/posts/quotes.go` `ListQuotes` (fan-out read of
  posts from many tenants with `/mesh/posts/get-many`, embeds, cards)
- `backend/internal/fanout`, `backend/internal/postsclient`

## Steps

1. New `backend/handlers/hub/posts/timeline.go` `ListTimeline`:
   `ListHubTimelineEntries` (purpose `hub:timeline:list`), group references
   by author tenant hint, read with `postsclient.GetMany` through
   `fanout` (2-second deadline, `not-homed` re-resolve once), drop
   not-found and unavailable results with no notice, keep entry order,
   attach embeds and owner cards the way `ListQuotes` does, fill
   `blocked_by_owner`, return `following_count` (`CountHubFollowing`). The
   next key comes from the last entry read, not the last post returned.
2. Register `/api/hub/timeline/list`.
3. `hub-ui`: none in this task.

## Tests

`backend/handlers/hub/posts/timeline_test.go`: a removed post and an
unavailable region are left out and the next key still advances; order
across two tenants; `following_count`.

## Checks

- `cd backend && go test ./handlers/hub/posts/...`
- `make test-go`, `make test-go-static`, `make test-go-lint`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- `/api/hub/timeline/list` serves the T14 contract.

## Carried over

From T10: reuse `markBlockedOwners` in `backend/handlers/hub/posts/relationships.go` (it reads the copies by the owners' handles) for `blocked_by_owner` on Timeline posts; `attachEmbeds` already calls it. From T12: the portal reads the following count with `useFollowingCountQuery` in `hub-ui/src/features/follows/queries.ts` (a `follows/list` call with `limit: 1`); T19 switches it to the Timeline response.

From T15: `ListHubTimelineEntries(reader, before_created_at, before_post_id, page_limit)` is keyset DESC on `(post_created_at, post_id)`; pass `limit + 1`.

From T16: `hubfollows.AddTimelinePost` (insert plus trim) and `EnqueueTimelinePost` are exported; the own entry is inserted by `addOwnEntry` in `backend/handlers/hub/posts/posts.go`. Entries carry `author_handle` and `author_tenant_id` as routing hints for `/mesh/posts/get-many`. Worker timers `fanOutHubPostsTimer` (CI 1s, dev and deploy 1m) and `trimHubTimelinesTimer` (24h) are in every `config.json`; a new post appears on a follower's Timeline after the next fan-out tick plus event delivery.
