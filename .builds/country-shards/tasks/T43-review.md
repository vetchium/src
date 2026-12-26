# T43 Review: Fix the findings of the branch review

## Requirements

All, and both source documents.

## Guides

`country-shards.md`, `review.md`, `writing.md`, `verification.md`

## Exemplars

`git diff main...HEAD`.

## Steps

1. Review the branch against both documents and `country-shards.md` in four passes by separate reviewers: backend and SQL; federation and security; portals and tests; docs and leftovers. Write each finding to Notes.
2. Fix them, run the checks, and repeat with new reviewers until one round has no finding.
3. Run all of `make test` on the final state.

## Tests

- `make test`.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- The last round of reviewers has no finding.
- The build directory is gone.

## Carried over
