# T17 Dev seed and documents: Add moderation

## Requirements

The build as a whole.

## Guides

`feature-build.md` (final task), `review.md`, `writing.md`, `database.md`
(seeds).

## Exemplars

- `backend/cmd/dev-seed/hub_posts.go` and its test; `db/db-seed/sgp.sql`.

## Steps

1. Seed in each region one administrator for each of the three permissions:
   `moderator@<region>.test`, `deleter@<region>.test`, and
   `suspender@<region>.test`.
2. The post seeder adds, through the APIs, open reports on a post, a reply, and a
   profile, and one hidden post. A rerun changes nothing.
3. `README.md`: the accounts and the seeded reports. `deploy/production/README.md`:
   how the first administrator grants the moderation permissions.
4. `docs/todo.md`: remove what this build does. Add appeals, reports of messages
   and Listings, a message to reporters, and blocking of domains, each with what
   must be decided first. Keep account deletion, and add that it must handle the
   moderation tables and `hub_suspended_accounts`.
5. `docs/thoughts-behind-vetchium.md`: takedowns are built; who decides; what the
   author sees.
6. `docs/query-locking.md`: the new queries.
7. `make test`. The developer said yes to one run on 2027-01-02. Another full run
   needs a new yes.

## Checks

`make test`.

## Acceptance

- `make test` passes, or only `video-demos-check-ready` fails.

## Carried over

From T07: the query inventory of `docs/query-locking.md` section 6 does not list
the moderation queries (`moderation_openings.sql`, `moderation_decisions.sql`,
`IsOrgApplicationOpeningHidden`). The emails of a deleted Opening's applicants
name it `Removed Opening` in every language.

From T19: `moderation_notices.sql` gained `GetModerationNoticePost`,
`GetModerationNoticeReply`, and `GetModerationNoticeOpening`.

From T14: the seeded hidden post shows its author the "Hidden by Vetchium" label
on the post page, Timeline, and profile.

From T18: those emails now use a translated title; nothing is left to do there.
`playwright/ui/orgs-openings.spec.ts` "rejection requires a note" can fail: its
text `Please add detail` is in two history rows once the history reloads. It
failed one of six runs in T18.
