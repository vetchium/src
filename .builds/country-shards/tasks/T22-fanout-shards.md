# T22 Timeline: Send one event to each country_shard with followers

## Requirements

CS-MSG-006.

## Guides

`country-shards.md`, `posts.md`, `federation.md`

## Exemplars

`backend/internal/workers/fan_out_hub_posts.go`; `ListHubFollowerTenants`; kind `hub-timeline-post-added`.

## Steps

1. Relationships know the follower's number: store it now beside `remote_tenant_id` (T31 removes the tenant). The number comes from the answer that the receiver already gets before its transaction (`resolveInitiator`), or from the local row. Make no directory call inside the transaction.
2. Fan-out: the author's own number is written directly; each other number with followers, local or remote, gets one event. The event names the destination number; its watermark key uses it. `RegisterTenantDestination` becomes a `country_shard` destination.
3. The receiver inserts entries only for readers of that number.
4. Update PST-TL-003 and PST-TL-009 and the tenant-destination rules in `federation.md`.

## Tests

- A post with followers in two numbers of one remote tenant sends two events and reaches each reader once.
- A redelivery changes nothing.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- `make test` passes.
- `git grep "TEMPORARY(T22)"` finds nothing.

## Carried over
