# T12 Playwright: Cover suspended accounts and notices

## Requirements

MOD-USR-001 to MOD-USR-007, MOD-ORG-001 to MOD-ORG-004, MOD-NTC-001 to
MOD-NTC-003.

## Guides

`playwright.md`, `moderation.md`.

## Exemplars

- `playwright/api/hub-auth.spec.ts`, `orgs-auth.spec.ts`, `orgs-domain.spec.ts`,
  `hub-applications.spec.ts`, and the mail helpers that they use.

## Steps

1. `playwright/api/admin-moderation-hub-users.spec.ts`: sessions, sign-in, reads
   from both regions, replies under another region's post, withdrawn
   applications, reinstatement.
2. `playwright/api/admin-moderation-orgs.spec.ts`: sessions, sign-in, Hub reads,
   reinstatement.
3. Notices with and without `notify`, and each remaining problem.

## Checks

`make playwright-check`, `make test-environment`, the two spec files, and the
four exemplar spec files. Milestone checks: `make sql-check`,
`make -k -j4 test-static-ready`.

## Acceptance

- Each operation of `BRIEF.md` has each of its problems covered, or a reason in
  `PLAYWRIGHT_UNTESTABLE_VARIANTS`.

## Carried over

From T05: use `playwright/lib/moderation.ts` (`AdminModerationAPI`,
`HubReportsAPI`, `seedAuthor`, the case cleanups).

From T08: `expectDecided` and `AdminModerationAPI.version`, `hideCase`,
`restoreCase`, and `deleteCase` are in the same file.

From T09: the withdraw job runs every 1s in CI. A suspended user's thread and
quote reads answer as a missing post; replies to it are `hub-post-not-found`;
a follow is `hub-follow-refused`. Replies and Repeats of the user in another
tenant disappear once `hub-account-moderated` arrives, so poll.

From T10: `login` of an `admin_suspended` Org answers `org-admin-suspended`
(`403`) with `reason_code` and `author_text` for the right password, before any
TOTP step, and `invalid-credentials` for a wrong one. Its sessions answer
`authentication-required`, its password reset requests still answer `202` and
send nothing, and its page, Openings, and Listings answer as not found.

From T11: the `queue-moderation-emails` job runs every
`workers.deliverHubEmailTimer`. The subjects are `A moderation decision by
Vetchium` (Hub) and `A moderation decision by Vetchium about your Org` (Org).
The `en-US` text body has `Concerns: Your post|reply|Article|Opening|account|Org`,
`Decision: Hidden|Restored|Deleted|Suspended|Reinstated`, `Reason: V101 Spam`,
and `From Vetchium:` before the author text. An Org email also has `Org:
<domain>`. It names no Opening. A restore or reinstatement has no reason.
