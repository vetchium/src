# T14 Hub portal: Report items and show moderation labels

## Requirements

MOD-UI-001, MOD-UI-002, MOD-UI-007, MOD-UI-009, MOD-PST-006, MOD-PST-007,
MOD-OPN-004, MOD-OPN-007, MOD-USR-002.

## Guides

`ui.md`, `ux.md`, `typescript.md`, `posts.md`, `articles.md`, `writing.md`,
`moderation.md`.

## Exemplars

- `hub-ui/src/features/posts/PostOwnerMenu.tsx`, `PostCard.tsx`, and
  `ReplyThread.tsx`; `hub-ui/src/pages/ProfileViewPage.tsx` (the menu).

## Steps

1. `hub-ui/src/features/moderation/`: `ReportDialog.tsx`, `api.ts`, and
   `ModerationLabel.tsx`. The idempotency key lasts until a definite answer.
2. The menu entry Report on another user's post, reply, Article, and profile,
   and a Report button on `OrgOpeningPage.tsx` and `OrgPage.tsx`. A post of
   another user has no menu today: add one with Report only.
3. The label on the author's own items; no Edit, re-share, or reply there.
   The Article editor of a hidden Article is read-only and says why.
4. The sign-in page; the application page of a hidden or deleted Opening.
5. Add Report and the label to the "Hub portal" tables of `posts.md` and
   `articles.md`.

## Tests

Unit tests for the key's life and for which items show Report.

## Checks

`make portal-ui-check`, `make hub-ui-check`, `make fmt`. Screenshots at 390 px
and in both themes.

## Acceptance

- Each Hub click path of MOD "Portals" works on the dev stack.

## Carried over

From T08: an applicant's offer, interview, and consent answers can return
`hub-opening-hidden`. A hidden Opening can stay in another region's cached
search results until the cache entry ends (OPN-SRCH-018), while its detail is
already not found. Reading a hidden Article answers `hub-post-not-found`.

From T18: emails call a deleted Opening `Removed Opening`, `Entfernte
Stellenanzeige`, and `நீக்கப்பட்ட வேலை வாய்ப்பு` (`deletedOpeningTitles` in
`backend/internal/email/renderer.go`). Use the same titles.

From T19: moderation emails link to `/u/<handle>/posts/<id>` (also an Article),
to the reply's permalink, and to `/articles/<id>/edit` for an unpublished
Article. Each of these pages must show the label of a hidden item.

From T13: `@vetchium/portal-ui/moderation` has `ReasonCodeSelect` (pass
`moderationReportReasonCodes` and `{code, group}` names from the portal's
translations), `reasonText(code, name)`, and `reasonsByGroup`. The Admin
translations of the reason names and groups are under `moderation.reasons` and
`moderation.reasonGroups` of `admin-ui/src/i18n/locales`; use the same words.
The Article Markdown component is now `@vetchium/portal-ui/articles` (also
`useImageRenewal`); `hub-ui/src/features/articles/ArticleMarkdown.tsx` only
gives it the translations.
