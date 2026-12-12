# T05 Playwright: Test Hub user search

## Requirements

PST-SRC-001 to PST-SRC-006.

## Guides

`agent-guides/playwright.md`, `posts.md`, `verification.md`, `writing.md`.
Read `playwright/AGENTS.md`.

## Exemplars

- `playwright/api/hub-follows.spec.ts` and `hub-blocks.spec.ts`: Hub user
  creation helpers, follow, block, mute, cleanup.
- The typed API client in `playwright/lib/` for Hub posts and follows; add a
  typed `searchUsers` and a raw `searchUsersRaw(unknown)` method.
- `lib/portals.ts` `apiOrigin(tenant)`; tenants `sgp`, `usa1`, `ind1`,
  `deu` (`config/ci/signup-regions.json`).

## Steps

1. Add the client methods.
2. Write `playwright/api/hub-user-search.spec.ts`. Give every user a
   `uniqueTestID`-based display name and handle so searches find only the
   test's own users.

## Tests

- `200` own region: match by display name substring, handle substring, and
  alias (if the test can set an alias on a seeded plan; otherwise note it
  covered by the Go test); case-insensitive; prefix matches first; the viewer
  left out.
- `200` another region (a viewer homed in `sgp` searching `usa1`): results
  come back with relationship fields.
- Relationship fields: `follow` `following` after a follow, `none` after an
  unfollow, `blocked` after the viewer blocks, `muted` after a mute,
  `blocked_by_them` after the other user blocks the viewer; no DID in the
  body.
- Pagination: `limit: 2` over 5 matches pages in order with no repeats and
  ends without `next_pagination_key`.
- `400` `validation-failed` naming `query` (1 code point, 65 code points,
  whitespace only, U+0000), `region` (missing, malformed, not in the
  catalog), `limit` (0, 51).
- `400` `invalid-pagination-key` for a tampered key.
- `401` without a session.
- `503` `hub-user-search-unavailable`: inject only if the CI stack offers a
  safe way (a catalog region that never answers); otherwise leave it listed
  as missing coverage and say so in the commit's task notes.

## Checks

`make playwright-check`, the new spec against `make test-environment`,
`make fmt`, `git diff --check`.

## Acceptance

Every non-`5xx` response of `/api/hub/users/search` has a named test.

## Carried over
