# T16 Timeline: Send one event to each country_shard with followers

## Requirements

CS-MSG-006.

## Guides

`country-shards.md`, `posts.md`, `federation.md`

## Exemplars

`backend/internal/workers/fan_out_hub_posts.go`; `ListHubFollowerTenants`; kind `hub-timeline-post-added`.

## Steps

1. Relationships know the follower's number: store it now beside `remote_tenant_id` (T22 removes the tenant).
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

## Carried over
