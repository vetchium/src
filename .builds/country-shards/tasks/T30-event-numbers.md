# T30 Federation: Address events by country_shard

## Requirements

CS-MSG-001 to CS-MSG-004, CS-MSG-006.

## Guides

`country-shards.md`, `federation.md`, `typespec.md`, `database.md`

## Exemplars

T29's commit; `facts/federation.md` section 4.

## Steps

1. Event envelopes, `federation_inbox`, `federation_outbox`, its history, and both watermark tables store numbers, no tenants. Digests cover numbers.
2. Use the shared receiver checks. The batch endpoints check each event; one refused event never fails the batch, and one refresh serves the whole batch.
3. The relay groups events by the tenant that the copy gives at this attempt.
4. Update `federation.md`: outbox and inbox.

## Tests

- In `backend/internal/federation/events` and `backend/handlers/mesh` integration tests: the cases of T29 for events, a batch with one misdirected event, and a duplicate from another tenant that now holds the number.

## Checks

BRIEF "Common rules".

## Acceptance

- No federation table or envelope holds a tenant id.

## Carried over

From T29: the receiver checks are in `backend/internal/federation/msgcheck`
(one `Checker` for a command or a whole batch). The relay takes a body with no
destination number and adds it. `shardtest.Receiving` is the table of a test
receiver. An account's number must match its local row, also in test helpers.
