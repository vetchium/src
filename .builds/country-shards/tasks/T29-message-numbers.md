# T29 Federation: Address commands by country_shard

## Requirements

CS-MSG-001 to CS-MSG-004.

## Guides

`country-shards.md`, `federation.md`, `typespec.md`, `database.md`, `mesh-topology.md`

## Exemplars

`facts/federation.md` section 4.

## Steps

1. Command envelopes carry `source_country_shard_id` and `destination_country_shard_id`. `federation_command_ledger` stores numbers, no tenant. Digests cover numbers.
2. The sender resolves the tenant from the copy at each attempt; an account whose number is unknown is looked up through `Accounts`.
3. Receiver checks of CS-MSG-003 in one shared package for commands and events. The certificate still names the calling tenant. Before a 421 the receiver loads the table once. It also refuses a message whose destination account has another number than the destination number.
4. `421`: the sender refreshes, then repeats once in the same attempt; then the normal retry.
5. Until T31, a handler that stores a tenant uses `Table.Tenant(source number)`, marked `TEMPORARY(T31)`.
6. Update `federation.md`: durable commands, routing cache, reads.

## Tests

- In `backend/internal/federation/commands` and `backend/handlers/mesh` integration tests: old copy at the sender; old copy at the receiver; directory down with known and unknown accounts; a spoofed number from a tenant that does not hold it; the same command repeated by another tenant that now holds the number; a stored refusal only with a current table.

## Checks

BRIEF "Common rules".

## Acceptance

- No command envelope or ledger holds a tenant id.

## Carried over
