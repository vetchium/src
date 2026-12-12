# T06 Hub UI: Add the Following page with user search

## Requirements

PST-UI-033, PST-UI-008 (changed), PST-UI-011, PST-UI-012, PST-UI-013,
PST-UI-014, PST-UI-018, PST-FOL-012, PST-SRC-001, PST-SRC-006.

## Guides

`agent-guides/posts.md`, `ui.md` (region display, global portals), `ux.md`
(page structure, URL-kept filters, reachability, check before done),
`typescript.md`, `playwright.md`, `verification.md`, `writing.md`.

## Exemplars

- Sidebar and routes: `hub-ui/src/components/common/AppShell.tsx` and
  `hub-ui/src/app/App.tsx` (find `/settings/blocks` and `/timeline`).
- Page layout: `hub-ui/src/pages/BlocksPage.tsx`, `TimelinePage.tsx`.
- Following list: `hub-ui/src/features/follows/FollowingTab.tsx`,
  `queries.ts` (`useFollowingQuery`, `useUnfollowMutation`).
- Follow control: `hub-ui/src/features/follows/FollowButton.tsx`,
  `followKey.ts`, `pollInterval.ts` (pending follow polling, idempotency key,
  muted dialog, blocked states).
- Region names: `portal-ui/src/region-picker.tsx`,
  `hub-ui/src/features/regions/RegionField.tsx`, and the session's region
  (`createSessionAPIOrigin` / session storage in portal-ui).
- Cards: `useProfileCards` in `hub-ui/src/features/posts/queries.ts` (not
  needed for results, which carry names and pictures).

## Steps

1. Add `hubAPI.searchUsers` in `hub-ui/src/api/` and a query hook
   `useUserSearchQuery(region, query)` (infinite, `limit` 20, enabled when
   the trimmed query has 2 or more code points, `keepPreviousData`).
2. Make the follow control usable from a result: refactor `FollowButton` so a
   caller can pass a known `RelationshipState` (the search result's
   `relationship`) instead of reading `/relationships/state`, keeping one
   implementation of PST-UI-011 to PST-UI-014 and PST-UI-018. After a follow
   or unfollow from a result, update that result's state at once and
   invalidate the following list and the search results.
3. Create `hub-ui/src/pages/FollowingPage.tsx` at `/following`: title
   "Following", one sentence, a search `Card` (region `Select` by hosting
   country starting on the session's region, a search `Input` with
   `allowClear`, results `List` with avatar, display name, `@address` linking
   to `/u/<handle>`, the follow control, Load more), then the following list
   (reuse `FollowingTab` or extract its list) with `following_count`. Keep
   `region` and `q` in the URL search params (`replace` while typing).
   States: fewer than 2 characters hint, loading, no results,
   `hub-user-search-unavailable` alert, other errors via `APIErrorAlert`,
   390px width.
4. Sidebar: add "Following" between "Timeline" and "Blocks and mutes" in the
   "Posts" group, selected on `/following`.
5. Locale keys in `en.ts`, `de.ts`, `ta.ts` for every new string (title,
   sentence, region label, search placeholder and label, hint, empty,
   unavailable). Write German and Tamil, not English copies.
6. Run the page on the dev stack and check screenshots per `ux.md` "Check
   before done" (light, dark, 390px, German).

## Tests

`playwright/ui/hub-following.spec.ts`:

- Journey: from Home, sidebar "Posts" then "Following" reaches the page; the
  sidebar marks "Following".
- The following list shows a followed user; Unfollow removes it.
- Search in the own region by part of a display name and by handle finds the
  test's user; Follow on a result changes it to Unfollow (or "Follow
  pending") and the user appears in the following list; Unfollow on a result
  changes it back.
- Search another region (pick it in the select) finds a user homed there.
- One character shows the hint and sends no request; a query with no match
  shows "No users match".
- A result the viewer blocked shows the disabled Follow with the unblock
  text; a result that blocked the viewer shows the PST-UI-012 text; Follow
  on a muted result opens the unmute dialog.
- `?region=` and `?q=` survive a reload and fill the controls.
- Load more appears with more than 20 matches and loads the rest.
- The profile owner's Following tab still works (existing test stays green).

## Checks

`make hub-ui-check`, `make portal-ui-check` and all portal checks if
`portal-ui` changed, `make playwright-check`, the new and changed UI specs
against `make test-environment`, `make fmt`, `git diff --check`.

## Acceptance

- `/following` is two clicks from Home and serves every Hub plan.
- Every PST-UI-033 state is reachable and tested.
- No literal text in TSX; all three locales updated.

## Carried over
