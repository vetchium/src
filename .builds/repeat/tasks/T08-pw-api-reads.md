# T08 Playwright: Test Repeats in the Timeline and Posts APIs

## Requirements

PST-RPT-009, PST-RPT-010, PST-RPT-011, PST-RPT-012, PST-RPT-013,
PST-RPT-014, PST-TL-007

## Guides

`agent-guides/playwright.md`, `playwright/AGENTS.md`,
`agent-guides/typescript.md`, `agent-guides/posts.md`

## Exemplars

- `playwright/api/hub-timeline.spec.ts` (waiting for fan-out, follows,
  cross-region readers)
- `playwright/api/hub-posts.spec.ts` (the profile list)

## Steps

1. `playwright/api/hub-timeline.spec.ts`. Run same-region and
   cross-region:
   - A reader who follows B but not A gets A's post when B repeats it,
     with `repeated_by.handle` B, at the Repeat time.
   - A reader who also follows A sees the post once, with no
     `repeated_by` (seen).
   - When C, also followed, repeats later, nothing changes.
   - A quote of the seen post by B appears as a new item.
   - A follows B: A's own post repeated by B does not reappear for A.
   - Repeater B's own Timeline gets no entry.
   - A reader who muted or blocked A does not get it, and muting A after
     delivery hides it.
   - B's undo leaves the delivered item.
   - A's removal of the original drops it.
   - The reader unfollowing B deletes B's repeat entry.
   - The reader unfollowing A keeps C's repeat of A's post.
2. `playwright/api/hub-posts.spec.ts`:
   - B's Posts list shows B's Repeat at the Repeat time with
     `repeated_by` B, and B's Repeat of their own post.
   - An undone Repeat is gone.
   - A removed original is left out.
   - A viewer who muted A does not see B's Repeat of A's post.

## Tests

The steps above. Each requirement ID appears in a test title or a comment
beside its assertion.

## Checks

- `make playwright-check`
- `make test-environment`, then in `playwright/` `npx playwright test
  api/hub-timeline.spec.ts api/hub-posts.spec.ts
  api/hub-post-repeats.spec.ts`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- Every case passes in both region scenarios where it applies.

## Carried over
