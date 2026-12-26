# T37 Openings: Search every tenant and merge the answers

## Requirements

Design section 9.

## Guides

`country-shards.md`, `openings.md`, `backend.md`, `go.md`, `federation.md`

## Exemplars

`backend/internal/fanout`; `backend/handlers/mesh/profile.go` for partial answers.

## Steps

1. hub-api searches its own database and all other tenants together, deadline 2 s, with `scope: home` for the home tenant only.
2. Merge by the sort values. Remove a second copy of (domain, number) and move both positions past it. The page key holds the filters once and one position for each tenant, with an end mark; its size fits the limit of `typespec/common/pagination.go` for ten tenants, or raise the limit.
3. A tenant that did not answer keeps its position and is named in `unavailable_locations`.
4. No user identity in any peer request. No tenant stores or logs the ideal-job text.

## Tests

- In `backend/internal/openingsearch` with fake tenants: merge order equals one sorted list over random data (property test) for every page size; duplicates; a slow, failing, and returning tenant; end of list.

## Checks

BRIEF "Common rules".

## Acceptance

- A search needs no directory.

## Carried over
