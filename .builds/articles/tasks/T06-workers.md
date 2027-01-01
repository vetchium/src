# T06 Workers: Keep unpublished Articles and the replies to Articles

## Requirements

ART-PUB-005 to ART-PUB-008, ART-RET-001, ART-RET-002, PST-RPL-008, PST-RPL-013,
PST-RET-001, PST-TL-003.

## Guides

`go.md`, `federation.md`, `articles.md`, `posts.md`.

## Exemplars

- `backend/internal/hubreplies/hubreplies.go` (the command handler and Settle).
- `backend/internal/workers/fan_out_hub_posts.go`, `clean_removed_hub_posts.go`,
  `purge_hub_posts.go` and their integration tests.

## Steps

1. The reply command handler answers `on_article`. Settle stores it. A result
   without the field is a decoding error: no deployed tenant sends one.
2. The fan-out job treats an `unpublished` Article as live. Confirm each Go
   state check, not only the SQL.
3. Cleanup and purge: confirm that no Go code treats "not live" as removed.
4. `hub-reply-edited` and `hub-reply-removed` for a post that is `unpublished`
   still change the reply copy.

## Tests

Integration tests: unpublish before the fan-out runs, then publish, and the
follower's entry exists; an unpublished Article keeps its replies after the
cleanup job; a 6-year-old Article, its live replies, and their texts stay after
the purge job, while a 6-year-old post goes; delete sends `hub-post-removed`.

## Checks

`make test-go`, `make test-go-static`, `make test-go-lint`, `make fmt`.

## Acceptance

- Every requirement above has a named test.

## Carried over
From T02: done already with tests: cleanup and retention select `removed` and
`taken_down`, retention leaves out Article posts and live replies with
`on_article`, the fan-out job handles an unpublished Article, and the
replier's settle stores `on_article` from the result. Left: the post owner's
tenant sets `on_article` in the `hub-post-reply-register` result
(`hubreplies.go`, still always false).
