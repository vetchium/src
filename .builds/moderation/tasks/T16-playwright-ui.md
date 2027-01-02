# T16 Playwright: Cover the moderation screens

## Requirements

MOD-UI-001 to MOD-UI-009.

## Guides

`playwright.md`, `ux.md`, `moderation.md`.

## Exemplars

- `playwright/ui/hub-post-journeys.spec.ts`, `admin-hub-signup-domains.spec.ts`,
  `orgs-openings.spec.ts`, and `playwright/lib/hub-post-menu.ts`.

## Steps

1. `playwright/ui/hub-reports.spec.ts`: one journey test for each Hub path of the
   "Portals" table, each refusal, and no Report on an own item.
2. `playwright/ui/hub-moderation-labels.spec.ts`: the labels, the read-only
   editor, and the sign-in of a suspended user.
3. `playwright/ui/admin-moderation.spec.ts`: the journey from Home to a case; the
   filters after a reload; open by reference; each decision dialog; a conflict;
   an administrator of each permission; one without any.
4. `playwright/ui/orgs-moderation.spec.ts`: the alert, the frozen actions, a
   deleted Opening, and the sign-in of a suspended Org.

## Checks

`make playwright-check`, `make test-environment`, the four spec files, and
`ui/hub-posts`, `ui/hub-post-replies`, `ui/hub-articles`,
`ui/hub-article-markdown`, `ui/orgs-applications`. Milestone checks:
`make sql-check`, `make -k -j4 test-static-ready`.

## Acceptance

- Each click path of the "Portals" table has a journey test.

## Carried over

From T12: every read of a suspended user's profile or post list answers
`hub-profile-not-found`, and of one post `hub-post-not-found`, from either
region. Every Hub read of an `admin_suspended` Org answers `hub-org-not-found`.
`playwright/api/admin-moderation-hub-users.spec.ts` and
`admin-moderation-orgs.spec.ts` seed both kinds of suspension.
