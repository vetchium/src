# T28 Openings: Search every tenant and merge the answers

## Requirements

Design section 9.

## Guides

`country-shards.md`, `openings.md`, `backend.md`, `go.md`, `federation.md`

## Exemplars

`backend/internal/fanout`; `backend/handlers/mesh/profile.go` for partial answers.

## Steps

1. hub-api searches its own database and all other tenants together, deadline 2 s, with `scope: home` for the home tenant only.
2. Merge by the sort values. Remove a second copy of (domain, number) and move both positions past it. The page key holds the filters once and one position for each tenant, with an end mark; its size fits the limit of `typespec/common/pagination.go` for ten tenants, or raise the limit.
3. A tenant that did not answer keeps its position, is named in `unavailable_locations`, and has a pause of 30 s for all searches of this process. `retry_unavailable` ignores the pause.
4. New package `answercache`: 5 minutes, bounded by bytes, oldest out first, safe for concurrent use. Key and exclusions by the design's table "Cache". Config key for size and time.
5. Logo links stay valid for longer than the cache time after the last use of a cached answer: raise the validity of logo links and enforce the relation in the config loader or a test.
6. Org name suggestions in the same way, never cached. No user identity in any peer request. No tenant stores or logs the ideal-job text.

## Tests

- Unit with fake tenants and a fake clock: merge order equals one sorted list over random data (property test) for every page size; duplicates; a slow, failing, and returning tenant; pause and retry; end of list; cache hit, expiry, and eviction; what is never cached.

## Checks

BRIEF "Common rules".

## Acceptance

- A search needs no directory.

## Carried over
