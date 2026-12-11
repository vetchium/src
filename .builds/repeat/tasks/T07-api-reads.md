# T07 Hub API: Show Repeats in the Timeline and the profile Posts tab

## Requirements

PST-RPT-012, PST-RPT-013, PST-RPT-014, PST-TL-006, PST-POS-011, PST-RD-001,
PST-RD-002

## Guides

`agent-guides/backend.md`, `agent-guides/federation.md`,
`agent-guides/go.md`, `agent-guides/posts.md`

## Exemplars

- `backend/handlers/hub/posts/timeline.go` (`readTimelinePosts`,
  `ListTimeline`)
- `backend/handlers/hub/posts/quotes.go` (`readQuotePosts`, the fan-out
  read by reference)
- `backend/handlers/hub/posts/posts.go` (`List`, `fill`, `wrapNext`)
- `backend/handlers/mesh/posts.go` (`RelayListPosts`, `PeerListPosts`) and
  `backend/internal/postread/postread.go` (`List`)

## Steps

1. `postread.List`: return `[]postsspec.MeshPostListItem`. A `repeat` row
   becomes a `repeat` item, with `MeshRepeatItem` built from the quote
   target columns and `created_at`. The keyset stays on the row.
2. `backend/handlers/mesh/posts.go`: serve the items. The local path in
   `posts.go` `List` reads the same items.
3. `backend/handlers/hub/posts/posts.go` `List`:
   - Build references to the originals of the `repeat` items and read them
     with `readQuotePosts`, as the Timeline does.
   - Drop originals that did not answer, and drop those whose owner
     `ListHubMutedOrBlockedAmong` returns for the viewer.
   - Set `RepeatedBy{Handle: profile owner handle, RepeatedAt: item
     created_at}`, attach embeds, apply `viewerFields`, and keep the item
     order.
   - The next key comes from the relay, so a short page still pages on.
4. `timeline.go`:
   - Before reading, drop repeat entries whose original owner
     `ListHubMutedOrBlockedAmong` returns.
   - Set `RepeatedBy` from the entry's repeater handle and `entry_at`.
   - The key stays on the last entry read.

## Tests

- `backend/handlers/hub/posts/timeline_test.go` and `posts_test.go`: the
  pure shaping helpers (refs from repeat items, `RepeatedBy`, order).
- `backend/handlers/mesh/posts_integration_test.go`: the relay answers
  `repeat` items.

## Checks

- `make test-go`, `make test-go-static`, `make test-go-lint`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- A Repeat appears in the repeater's Posts list and in a follower's
  Timeline with `repeated_by`.

## Carried over
