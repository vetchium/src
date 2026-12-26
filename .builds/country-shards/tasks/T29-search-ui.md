# T29 Hub portal: Search the Openings of every tenant

## Requirements

Design section 9, OPN-SRCH-009, PROF-JOB-006.

## Guides

`country-shards.md`, `ui.md`, `ux.md`, `openings.md`, `hub-profile.md`, `writing.md`, `playwright.md`

## Exemplars

`facts/opening-search.md` sections 5 and 8.

## Steps

1. Remove the region picker and the `region` URL parameter. Show a notice that names the missing locations and says that Openings of other countries can be missing too, with "Try again".
2. Next to the best-match control, say that the ideal-job text goes to every location, without the name or the account.
3. Hub Home uses `scope: home`.
4. Rewrite OPN-SRCH-001, 002, 005 to 010, 013, 014, OPN-GEN-001, PROF-JOB-005, and the k6 workload. Remove what the change makes unused in en, de, and ta.

## Tests

- Playwright API and UI: a search finds an Opening of every tenant; paging over several tenants shows each Opening once; one tenant stopped gives the notice, and "Try again" finds it after its return; best match over tenants; suggestions; apply to a remote result.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- `make test` passes.

## Carried over
