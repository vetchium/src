# T15 Orgs portal: Show hidden Openings and the suspension

## Requirements

MOD-OPN-003, MOD-OPN-006, MOD-OPN-007, MOD-ORG-002, MOD-UI-007, MOD-UI-009.

## Guides

`ui.md`, `ux.md`, `typescript.md`, `openings.md`, `hiring-pipeline.md`,
`writing.md`, `moderation.md`.

## Exemplars

- The Opening detail and list pages and the Application detail page of
  `orgs-ui/src/pages`; `orgs-ui/src/pages/LoginPage.tsx`.

## Steps

1. The hidden alert on the Opening detail, and the tag in the list.
2. Every action that MOD-OPN-003 freezes shows disabled with the reason, on the
   Opening, pipeline, application, interview, and provider work pages. One shared
   component gives the reason.
3. The localized title of a deleted Opening wherever a title shows.
4. The sign-in page for `org-admin-suspended`.

## Tests

Unit tests for the title helper.

## Checks

`make portal-ui-check`, `make orgs-ui-check`, `make fmt`. Screenshots at 390 px
and in both themes.

## Acceptance

- No enabled button leads to `org-opening-hidden`, except after a race.

## Carried over

From T14: hub-ui shows a suspension in `APIErrorAlert`, by problem type, with
`features/moderation/ModerationLabel` titled by a locale key. The reason names
are `moderation.reasons.<code>` in the hub-ui and admin-ui locales; `portal-ui/moderation`
has `reasonText` and `ReasonNames`.

From T07: the history labels for `offer_deadline_moved` and actor `admin` are
already in the three orgs-ui locales. A deleted Opening arrives with the title
`Removed Opening` and `deleted: true`; show a localized title. Its Opening
history has no `closed` entry.

From T18: that history has a `deleted` entry instead. Each entry has the
required field `actor` (`org_user`, `system`, `admin`); its labels and the page
are done. Duplicate of a hidden Opening stays enabled; duplicate of a deleted one
answers `org-opening-hidden`, so disable it. Keep set job owner and the end of an
engagement enabled. Use the titles of `deletedOpeningTitles` in
`backend/internal/email/renderer.go`. The activity statement and its CSV are made
in the browser and also show the stored title.
