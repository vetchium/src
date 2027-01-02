# T18 Moderation: Close the gaps in hidden and deleted content

## Requirements

MOD-DEC-001 to MOD-DEC-004, MOD-PST-001 to MOD-PST-008, MOD-OPN-001 to
MOD-OPN-007.

## Guides

`review.md`, `go.md`, `backend.md`, `database.md`, `country-shards.md`,
`federation.md`, `posts.md`, `articles.md`, `openings.md`, `hiring-pipeline.md`,
`marketplace.md`, `moderation.md`.

## Exemplars

- The commits of T06 (`b1f71639`), T07 (`34ce6329`), and T08 (`0e5dfdd3`).

## Steps

1. Review the whole diff of the three commits. Nobody has read T07 in full.
   Look first at: words of hidden content in any answer; the freeze under
   concurrent hide and hiring write; lock order; each tenant-crossing refusal;
   each read of an Opening's cleared content; counts after each order of hide,
   owner hide, edit, remove, and restore; audit and log content.
2. Fix every finding, with a test that fails without the fix.
3. Apply these decisions:
   - `duplicate` of a deleted Opening answers `org-opening-hidden`.
     Duplicating a hidden Opening stays allowed.
   - An email or other server-made text that names a deleted Opening uses a
     translated title in each locale, never the stored English title.
   - `set-job-owner` stays open, because the job owner is the agency's own
     record. Remove `org-opening-hidden` from its contract, and from
     `upload-offer-letter`, which names no Opening.
   - A hidden Opening can stay in another region's cached search results for the
     TTL of OPN-SRCH-018. Say so in MOD-OPN-002.
   - Name the writes that stay open in MOD-OPN-003: duplicate, set job owner,
     and the end of an engagement with its cascade.
   - The history of an Opening records its deletion, with the actor `admin`.

## Tests

One for each fix and decision.

## Checks

`make typespec-check`, `make sqlc`, `make sql-check`, `make test-go`,
`make test-go-static`, `make test-go-lint`, `make playwright-check`, `make fmt`,
`make test-environment`, then `api/admin-moderation-posts`,
`api/admin-moderation-openings`, `api/hub-post-replies`, and the specs of each
area that a fix touches. Milestone checks: `make -k -j4 test-static-ready`.

## Acceptance

- The review read every changed file of the three commits.

## Carried over
