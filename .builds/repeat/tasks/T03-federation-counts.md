# T03 Federation: Count Repeats in the original owner's tenant

## Requirements

PST-RPT-007, PST-RPL-013, PST-RET-001, PST-QTE-013

## Guides

`agent-guides/federation.md`, `agent-guides/backend.md`,
`agent-guides/database.md`, `agent-guides/go.md`, `agent-guides/posts.md`

## Exemplars

- `backend/internal/hubquotes/hubquotes.go` (`RegisterEvents`,
  `applyQuoted`, `applyUnquoted`, `EnqueueQuoted`, `EnqueueUnquoted`,
  `ShareWatermark`) and `hubquotes_integration_test.go`
- `backend/internal/federation/eventkinds/registry.go`
- `backend/internal/workers/clean_removed_hub_posts.go`,
  `backend/internal/workers/purge_hub_posts.go`

## Steps

1. Add the package `backend/internal/hubrepeats` (`hubrepeats.go`), modeled
   on `hubquotes`:
   - `RegisterEvents` registers `hub-post-repeated` and
     `hub-post-unrepeated` with origin
     `PayloadOrigin("repeater_hub_user_did")` and a shared watermark.
   - `applyRepeated` locks the original with `LockHubPostForQuote`. It
     records nothing when the original is missing or not live, or when the
     owner's relationship row has `is_blocked` for a repeater who is not
     the owner. Otherwise it runs `InsertHubPostRepeat` and, when a row was
     inserted, `IncrementHubPostRepeatCount`.
   - `applyUnrepeated` locks first, runs `DeleteHubPostRepeat`, and
     decrements only when a row was deleted.
   - `EnqueueRepeated(ctx, q, Repeated{...})` and `EnqueueUnrepeated(...)`
     use aggregate type `hub_post`, the Repeat ID, and the Repeat's
     `version`, with the original owner as destination.
2. Register the package in
   `backend/internal/federation/eventkinds/registry.go`.
3. `clean_removed_hub_posts.go`: add the step "delete at most 1,000 repeat
   index rows" (`DeleteHubPostRepeatsForCleanup`) after the quote-row step,
   and audit it as the quote step does.
4. `purge_hub_posts.go`: for each retired Repeat, call `EnqueueUnrepeated`
   in the same commit, next to the `hub-post-unquoted` enqueue.

## Tests

- `backend/internal/hubrepeats/hubrepeats_integration_test.go`:
  - repeated: inserts and counts once, and a replay is a no-op;
  - a missing or removed original records nothing;
  - a blocked repeater records nothing;
  - the owner repeating their own post is counted;
  - unrepeated decrements once, and a second unrepeated does not.
- `backend/internal/workers/hub_posts_integration_test.go`: cleanup deletes
  the repeat index rows.
- `backend/internal/workers/purge_hub_posts_integration_test.go`: a retired
  Repeat enqueues `hub-post-unrepeated`.

## Checks

- `make test-go`, `make test-go-static`, `make test-go-lint`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- Each event registers once, and `make test-go` covers both receivers.

## Carried over
