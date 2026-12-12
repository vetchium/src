# T01 Hub posts: Return the newest sub-replies with newest_first

## Requirements

PST-THR-013 (changed: with `newest_first` the sub-replies are the newest,
newest first), PST-THR-003, PST-THR-004, PST-THR-005, PST-THR-010,
PST-RD-002.

## Guides

`agent-guides/posts.md`, `go.md`, `backend.md`, `database.md`,
`typespec.md`, `playwright.md`, `verification.md`, `writing.md`.

## Exemplars

- `backend/internal/db/queries/hub_replies.sql`, query
  `ListHubPostSubReplies` (oldest first, one `LATERAL` read per parent).
- `backend/internal/postread/replies.go`, `Reader.Thread` (line ~100) and
  its call of `ListHubPostSubReplies` (line ~182).
- `backend/internal/db/hub_replies_integration_test.go` for sub-reply tests.
- `playwright/api/hub-post-replies.spec.ts` for `list-replies` with
  `sub_reply_limit`.

## Steps

1. Add the query `ListHubPostNewestSubReplies` beside
   `ListHubPostSubReplies` in `hub_replies.sql`: same columns, same
   visibility predicate, `ORDER BY r.created_at DESC, r.reply_id DESC`
   inside the `LATERAL`, and the outer order
   `s.parent_reply_id, s.created_at DESC, s.reply_id DESC`. Comment it with
   PST-THR-013. Keep one statement for the whole page (PST-RD-002).
2. In `Reader.Thread`, call the new query when `newestFirst` is true and the
   list is top-level with a sub-reply limit above 0; keep the old query
   otherwise. Keep the mute filter (PST-THR-005) and `blocked_by_author`
   (PST-THR-010) on the sub-replies of both paths.
3. Update the doc comment of `sub_reply_limit` and `sub_replies` in
   `typespec/hub/posts/replies.tsp`, `.go`, and `.ts` to say the order
   follows the list (oldest without `newest_first`, newest with it). No wire
   change.
4. Run `make sqlc`.

## Tests

- Go integration test in `backend/internal/db/hub_replies_integration_test.go`
  (or the `postread` test that exercises `Thread`, whichever covers
  `ListHubPostSubReplies` today): a parent with 4 sub-replies returns the 2
  newest, newest first, with `newest_first`; returns the 2 oldest, oldest
  first, without it; hidden rows follow PST-THR-003 in both orders.
- `playwright/api/hub-post-replies.spec.ts`: `list-replies` with
  `newest_first: true, limit: 10, sub_reply_limit: 2` on a post with 3
  top-level replies, one holding 3 sub-replies, returns the 2 newest
  sub-replies newest first; the same call without `newest_first` returns
  the 2 oldest, oldest first; a muted author's sub-reply is left out in the
  newest order too.

## Checks

`make sqlc`, `make sql-check`, `go test ./...` in `backend`, `make test-go`,
`make test-go-static`, `make typespec-check`, `make playwright-check`, the
changed Playwright API spec against `make test-environment`, `make fmt`,
`git diff --check`.

## Acceptance

- Both orders return the right sub-replies in one statement per page.
- Contract comments state the order rule.
- New tests pass and existing reply tests still pass.

## Carried over
