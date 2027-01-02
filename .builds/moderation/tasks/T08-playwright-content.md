# T08 Playwright: Cover decisions on content

## Requirements

MOD-DEC-001 to MOD-DEC-004, MOD-PST-001 to MOD-PST-008, MOD-OPN-001 to
MOD-OPN-007.

## Guides

`playwright.md`, `moderation.md`.

## Exemplars

- `playwright/api/hub-post-replies.spec.ts`, `hub-articles.spec.ts`,
  `orgs-application-transitions.spec.ts`, `hub-org-openings.spec.ts`.

## Steps

1. `playwright/api/admin-moderation-posts.spec.ts`: hide, restore, delete of a
   post, quote, reply, and Article, seen by the author, another user of the
   region, and a user of another region; each permission alone.
2. `playwright/api/admin-moderation-openings.spec.ts`: the Hub reads, the frozen
   writes, withdraw, restore, delete.
3. Each problem of the four operations.

## Checks

`make playwright-check`, `make test-environment`, the two spec files, and the
four exemplar spec files. Milestone checks: `make sql-check`,
`make -k -j4 test-static-ready`.

## Acceptance

- An administrator with only `admin:moderate_content` cannot delete, and one
  with only `admin:delete_content` cannot hide.

## Carried over

From T05: `playwright/lib/moderation.ts` has `AdminModerationAPI` (seeded
administrators per tenant, every operation, `openCase`, `getCase`),
`seedAuthor` for a paid author in `usa1`, which offers no paid plan, and
`cleanupCastCases` and `cleanupModerationCases`, which delete cases before the
owners go. Create no administrator in `deu`. Once decisions exist, check that
the case cleanup still removes them.

From T06: the author also gets a hidden post through get-many, so the author's
own Timeline shows it with its `moderation` label. Embeds, quote targets,
Repeats, and other users' Timelines do not. A hidden reply on a removed post
becomes `post_removed`. A decision on a case without the needed state answers
`moderation-state-conflict` (409), a stale version
`moderation-case-version-conflict`.

From T07: on a hidden or deleted Opening every Org write, and each provider
write, answers `org-opening-hidden` (409) before its version check; duplicate
is allowed and withdraw works. The applicant's accept, decline, interview, and
consent answers give `hub-opening-hidden`, apply gives
`hub-opening-not-accepting`, the public detail `hub-opening-not-found`. Delete
sets the live title to `Removed Opening` and `deleted: true`; Hub list rows
carry `opening_deleted`. Restore moves open offers' `respond_by` and adds the
history action `offer_deadline_moved` with actor `admin`.
