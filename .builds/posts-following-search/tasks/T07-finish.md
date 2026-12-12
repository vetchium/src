# T07 Posts: Finish the Following page build

## Requirements

All requirements of T01 to T06; `agent-guides/review.md`.

## Guides

`agent-guides/feature-build.md` (final task), `review.md`,
`verification.md`, `writing.md`.

## Steps

1. Update `README.md` only if a developer-facing command, service, config,
   or seeded account changed.
2. Confirm `docs/todo.md` holds the global user search item (added in the
   plan commit) and add any other deferred item found during the build.
3. Grep `agent-guides/` for text that still says a post's time opens the
   post page, "View all replies", "Open original post", or that user search
   is not built; fix it.
4. Run `make test`. If only `video-demos-check` fails, run
   `make -k test-static-ready`, `make test-environment`, and
   `make playwright-test-run` instead, as `feature-build.md` says. Leave
   `video-demos/` alone.
5. Map every new contract response and UI behavior to a named test in the
   task notes.

## Tests

The full suite.

## Checks

`make test`.

## Acceptance

`make test` passes (or only the video demo check fails, with the other
targets green), and `.builds/posts-following-search/` is removed by the
commit script.

## Carried over

From T05: `503` `hub-user-search-unavailable` has no Playwright test: the CI stack has no catalog region that never answers and stopping a mesh-api would disturb parallel specs. Go tests cover the relay failure (`backend/handlers/hub/follows/search_test.go`).

From T06: the ux.md screenshot check ran on the CI stack (light, dark, 390px, German), not the dev stack. `playwright/ui/hub-foundation.spec.ts` menu counts rose from 11 to 12 for the new "Following" entry.
