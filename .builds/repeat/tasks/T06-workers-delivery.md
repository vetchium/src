# T06 Workers: Deliver Repeats to followers' Timelines

## Requirements

PST-RPT-009, PST-RPT-010, PST-RPT-011, PST-TL-003, PST-TL-004,
PST-TL-005, PST-TL-007, PST-TL-008, PST-FOL-005, PST-FOL-006

## Guides

`agent-guides/federation.md`, `agent-guides/backend.md`,
`agent-guides/database.md`, `agent-guides/go.md`, `agent-guides/posts.md`

## Exemplars

- `backend/internal/workers/fan_out_hub_posts.go` and
  `fan_out_hub_posts_integration_test.go`
- `backend/internal/hubfollows/events.go` (`TimelinePost`,
  `EnqueueTimelinePost`, `applyTimelinePostAdded`) and
  `backend/internal/hubfollows/hubfollows.go` (`AddTimelinePost`,
  `insertBackfill`, `deleteTimelineEntries`, `trimTimeline`)
- `backend/internal/workers/trim_hub_timelines.go`

## Steps

1. `hubfollows.TimelinePost`: add `RepeatOf *RepeatOf` (owner DID, handle,
   tenant, post ID). `EnqueueTimelinePost` sets the payload's `repeat_of`
   from it.
2. `fan_out_hub_posts.go`: for a row of `kind` `repeat`, fill `RepeatOf`
   from the quote target columns that `ListHubPostsToFanOut` returns. The
   "not live" rule already stops an undone Repeat.
3. `applyTimelinePostAdded`: after the PST-TL-005 copy check on the
   author, which is the repeater for a Repeat, a payload with `repeat_of`
   takes a new path:
   - skip when the reader is the original owner;
   - skip when `ListHubMutedOrBlockedAmong` returns the original owner;
   - otherwise call `InsertHubTimelineRepeatEntry` with the original's
     post ID and owner, `entry_at` = `post_created_at`, and the repeater
     fields, then trim.

   A payload without `repeat_of` keeps the direct path, whose insert now
   replaces a repeat entry.
4. Check that `insertBackfill`, `deleteTimelineEntries`, and the
   pending-follow reaper use the T02 queries unchanged and that no Go code
   still names `post_created_at` for entries.

## Tests

- `backend/internal/workers/fan_out_hub_posts_integration_test.go`:
  - a Repeat fans out with `repeat_of`;
  - an undone Repeat stops fan-out mid-cursor.
- `backend/internal/hubfollows/hubfollows_integration_test.go`:
  - a follower of the repeater gets a repeat entry at the Repeat time;
  - a reader who already holds the post gets nothing new;
  - a second Repeat by another followee changes nothing;
  - the original owner gets nothing;
  - a reader who muted or blocked the original owner gets nothing;
  - a direct event after a repeat entry replaces it;
  - unfollowing the repeater deletes the repeat entry;
  - unfollowing the original owner keeps a third user's repeat entry.
- `backend/internal/workers/trim_hub_timelines_integration_test.go`: trim
  by `entry_at`.

## Checks

- `make test-go`, `make test-go-static`, `make test-go-lint`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- Every listed case passes on scratch databases.

## Carried over
