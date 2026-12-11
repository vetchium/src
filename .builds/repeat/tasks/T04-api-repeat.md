# T04 Hub API: Serve repeat and undo-repeat with repeat counts

## Requirements

PST-RPT-001, PST-RPT-002, PST-RPT-003, PST-RPT-004, PST-RPT-005,
PST-RPT-006, PST-RPT-008, PST-POS-003, PST-POS-013

## Guides

`agent-guides/backend.md`, `agent-guides/go.md`, `agent-guides/database.md`,
`agent-guides/federation.md`, `agent-guides/posts.md`

## Exemplars

- `backend/handlers/hub/posts/quotes.go`: `CreateQuote`,
  `readTimelineTarget`, `ownTargetRefusal`, and the `RunIdempotent` and
  `Recorded` use
- `backend/handlers/hub/posts/posts.go`: `Remove` (removal with an event),
  `admitPost` (the PST-POS-003 lock and count), `viewerFields`
- `backend/internal/postread/postread.go`: `post()`

## Steps

1. `backend/handlers/hub/posts/quotes.go`: let `readTimelineTarget` serve
   both callers. Quote keeps `ownTargetRefusal`. Repeat skips it and maps a
   refusal to `hub-post-repeat-refused`, both locally
   (`postread.ErrQuoteRefused`) and from the remote problem. For an own
   post, Repeat reads locally with no block check: pass the repeater DID
   only when it differs from the owner, or add a reader method that skips
   the check.
2. Add `backend/handlers/hub/posts/repeats.go`:
   - `Repeat(s)` decodes `RepeatPostRequest` and runs in
     `handlerauth.RunIdempotent`. It reads the target before the
     transaction, and skips that read when `handlerauth.Recorded` finds an
     answer.
   - In one transaction it checks `GetHubLiveRepeat` (when found, answers
     `200` with that ID), then runs `admitPost`'s lock and count, then
     `InsertHubRepeatPost`. A conflict there re-reads and answers `200`.
     Then it calls `hubrepeats.EnqueueRepeated` and answers `201`.
   - It inserts no Timeline entry for the repeater.
   - `UndoRepeat(s)` runs `RemoveHubRepeat` and, when a row was removed,
     `hubrepeats.EnqueueUnrepeated` in one transaction, and answers `204`
     either way.
3. Register both routes in `backend/internal/routes/hub_routes.go`.
4. `backend/internal/postread/postread.go` `post()`: set `RepeatCount` from
   the row. Set it on mesh posts and embeds the same way.
5. `backend/handlers/hub/posts/posts.go` `viewerFields` (or its caller):
   for each page of `Post`s, one `ListHubLiveRepeatTargets` call sets
   `ViewerRepeated`. Apply it to `get`, `list`, `list-quotes`,
   `timeline/list`, and the `create-quote` response.

## Tests

- `backend/handlers/hub/posts/repeats_test.go`: request validation and the
  refusal mapping, in the style of `quotes_test.go`.
- `backend/internal/db` or handler integration tests, where the package
  runs them: a repeat replay with the same key answers the same ID.

## Checks

- `make test-go`, `make test-go-static`, `make test-go-lint`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- `repeat` and `undo-repeat` answer as the contract says against
  `make test-environment`.
- `repeat_count` rises after the event arrives.

## Carried over
