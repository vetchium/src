# T38 Openings: Cache answers and pause tenants that do not answer

## Requirements

Design section 9, "Rules of the search" and "Cache".

## Guides

`country-shards.md`, `openings.md`, `backend.md`, `go.md`, `object-storage.md`

## Exemplars

T37's commit; `readURLTTL` in `backend/internal/objectstorage/client.go`.

## Steps

1. A tenant that did not answer has a pause of 30 s for all searches of this process. `retry_unavailable` ignores the pause.
2. New package `answercache`: 5 minutes, bounded by bytes, oldest out first, safe for concurrent use. Key and exclusions by the design's table "Cache". Config key for size and time.
3. Logo links stay valid for longer than the cache time after the last use of a cached answer: raise the validity of logo links and enforce the relation in the config loader or a test.
4. Org name suggestions ask every tenant in the same way, with the pause, and are never cached.

## Tests

- With a fake clock: pause and retry; cache hit, expiry, and eviction; what is never cached; a paused tenant with a cached answer is not shown as missing.

## Checks

BRIEF "Common rules".

## Acceptance

- Concurrent searches pass `go test -race`.

## Carried over
