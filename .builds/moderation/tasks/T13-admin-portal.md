# T13 Admin portal: Work through moderation cases

## Requirements

MOD-PRM-001, MOD-CAS-001 to MOD-CAS-007, MOD-DEC-002, MOD-DEC-003, MOD-UI-003
to MOD-UI-006, MOD-UI-008, MOD-UI-009.

## Guides

`ui.md`, `ux.md`, `typescript.md`, `authorization.md`, `writing.md`,
`moderation.md`.

## Exemplars

- `admin-ui/src/pages/HubSignupDomainsPage.tsx`, `AuditLogsPage.tsx`, and
  `admin-ui/src/components/common/AppShell.tsx`.
- `SidePanel` in `@vetchium/portal-ui/shell`; `NavigationLabel` and
  `inboxRefresh` in `@vetchium/portal-ui/inbox`.
- `OpeningView` in `@vetchium/portal-ui/openings`, and the Article Markdown of
  `hub-ui/src/features/articles`.

## Steps

1. `portal-ui/src/moderation`: the code list by group, as a select and as a
   label. Each portal passes its own translations.
2. Move the Article Markdown component to `portal-ui` so that both portals use it.
   Keep its tests and its lazy loading. hub-ui must render as before.
3. `admin-ui/src/features/moderation/`: `api.ts`, `queries.ts`, the decision
   dialogs, and the target views.
4. `ModerationPage.tsx` at `/moderation` and `ModerationCasePage.tsx` at
   `/moderation/:caseId`. Filters and page in the URL. A version conflict reads
   the case again and says so.
5. The sidebar entry with its count, and the permission names in every locale.

## Tests

Unit tests for the URL filters and the code groups.

## Checks

`make portal-ui-check`, `make admin-ui-check`, `make hub-ui-check`,
`make orgs-ui-check`, `make fmt`. Check each screen at 390 px and in both themes
by screenshot.

## Acceptance

- Each state of `ux.md` "Before building" exists for both pages.

## Carried over
