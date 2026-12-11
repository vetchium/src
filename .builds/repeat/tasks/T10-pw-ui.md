# T10 Playwright: Test the Repeat screens

## Requirements

PST-UI-019, PST-UI-020, PST-UI-021, PST-RPT-010, PST-RPT-014

## Guides

`agent-guides/playwright.md`, `playwright/AGENTS.md`,
`agent-guides/typescript.md`, `agent-guides/ux.md`

## Exemplars

- `playwright/ui/hub-post-quotes.spec.ts`, `playwright/ui/hub-timeline.spec.ts`
- `playwright/ui/hub-post-journeys.spec.ts` (journey tests from Home)

## Steps

1. New `playwright/ui/hub-post-repeats.spec.ts`:
   - The re-share icon opens a menu with Repeat and Quote.
   - Repeat shows "Repeated", and the menu then offers Undo repeat; Undo
     repeat shows "Repeat undone".
   - Quote is disabled with its reason on your own post, and Repeat stays
     enabled there.
   - The icon is disabled for a viewer the owner blocked.
   - A follower's Timeline shows "Repeated by @b", and the link opens B's
     profile.
   - B's own Posts tab shows "You repeated".
   - The repeat count shows as text once above 0.
2. `playwright/ui/hub-post-journeys.spec.ts`: add the journey Home, then
   sidebar "Posts", then "Timeline", then a post's re-share icon, then
   Repeat.

## Tests

The steps above. Each requirement ID appears in a test title or a comment
beside its assertion.

## Checks

- `make playwright-check`
- `make test-environment`, then in `playwright/` `npx playwright test
  ui/hub-post-repeats.spec.ts ui/hub-post-journeys.spec.ts`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- Every UI rule in Requirements has a passing test.

## Carried over
