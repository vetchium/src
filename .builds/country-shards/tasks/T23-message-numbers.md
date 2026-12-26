# T23 Federation: Address commands and events by country_shard

## Requirements

CS-MSG-001 to CS-MSG-004.

## Guides

`country-shards.md`, `federation.md`, `typespec.md`, `database.md`, `mesh-topology.md`

## Exemplars

`facts/federation.md` section 4.

## Steps

1. Envelopes carry `source_country_shard_id` and `destination_country_shard_id`. `federation_command_ledger`, `federation_inbox`, `federation_outbox`, its history, and the watermarks store numbers, no tenants. Digests cover numbers.
2. The sender resolves the tenant from the copy at each attempt; an account whose number is unknown is looked up through `Accounts`.
3. Receiver checks of CS-MSG-003 in one shared function for commands and events. The certificate still names the calling tenant.
4. `421`: refresh, then repeat once in the same attempt; then the normal retry.
5. Update `federation.md`: durable commands, outbox and inbox, routing cache, reads.

## Tests

- Integration: old copy at the sender; old copy at the receiver; directory down with known and unknown accounts; a spoofed number from a tenant that does not hold it; the same command and the same event repeated by another tenant that now holds the number; a stored refusal only with a current table.

## Checks

BRIEF "Common rules".

## Acceptance

- No federation table or envelope holds a tenant id.

## Carried over
