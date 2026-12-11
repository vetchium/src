# T05 Playwright: Test the repeat and undo-repeat APIs

## Requirements

PST-RPT-002, PST-RPT-003, PST-RPT-004, PST-RPT-005, PST-RPT-006,
PST-RPT-007, PST-RPT-008, PST-POS-003

## Guides

`agent-guides/playwright.md`, `playwright/AGENTS.md`,
`agent-guides/typescript.md`, `agent-guides/posts.md`

## Exemplars

- `playwright/api/hub-post-quotes.spec.ts` (same-region and cross-region
  scenarios, polling for the quote count)
- `playwright/lib/hub-posts.ts` (`HubQuotesAPI`, `Cast`)

## Steps

1. `playwright/lib/hub-posts.ts`: add `HubRepeatsAPI` with
   `repeat(owner, postId, key?)` and `undoRepeat(postId)`, and add both
   operations to the operation unions.
2. New `playwright/api/hub-post-repeats.spec.ts`. Run each case in a
   same-region and a cross-region scenario where it applies:
   - repeating another user's post answers `201` with `repeat_post_id`;
   - a second repeat answers `200` with the same ID;
   - the same `Idempotency-Key` replays;
   - repeating your own post answers `201`;
   - repeating a quote post answers `201`;
   - a missing post, a removed post, a reply ID, and a Repeat ID each
     answer `hub-post-not-found`;
   - a malformed `post_id` answers `validation-failed`;
   - a repeater blocked by the owner gets `hub-post-repeat-refused`;
   - `repeat_count` reaches 1 (poll) and the owner's own Repeat counts;
   - `viewer_repeated` is true for the repeater and false for another
     viewer;
   - `undo-repeat` answers `204`, the count returns to 0, and
     `viewer_repeated` is false;
   - a second undo answers `204`;
   - a new Repeat after an undo gets a new ID;
   - `posts/get`, `edit`, `remove`, and `set-replies` with a Repeat ID
     answer `hub-post-not-found`.
3. If `playwright/api/hub-posts.spec.ts` has a PST-POS-003 limit test, add
   a case there showing that a Repeat counts toward the limit.

## Tests

The steps above. Each requirement ID appears in a test title or a comment
beside its assertion.

## Checks

- `make playwright-check`
- `make test-environment`, then in `playwright/`
  `npx playwright test api/hub-post-repeats.spec.ts`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- Contract coverage lists `repeat` and `undo-repeat` with every declared
  problem covered.

## Carried over
