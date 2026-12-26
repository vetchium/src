# T03 Contacts: Lock the Org only to create a counted Contact

## Requirements

Q4, Q5.

## Guides

`country-shards.md`, `database.md`, `marketplace.md`

## Exemplars

`backend/handlers/orgs/contacts/write.go`, `requests.go`; `backend/internal/agencyconversations/requests.go`; `LockOrgForContacts`, `LockOrgContact`, `CreateOrgContact`, `CreateOrgContactForHubRequest`.

## Steps

1. Notes: lock the Contact first. Only when none exists, roll on to the Org lock and read the Contact again. Never take the Org lock while holding a Contact lock.
2. Hub user's chat request: create the Contact with `ON CONFLICT DO NOTHING`, then lock the Contact. Take no Org lock.
3. `CreateOrgContact`: handle the conflict with a Contact created by a chat request, without a unique violation and without counting twice.
4. Keep the Org lock in the agency's own chat request.
5. Q5: add `BenchmarkApplyToOneOpening` to `backend/internal/hubapply` (skips without a database). Measure 1, 8, and 32 parallel applicants on one Opening. Record lock time, rate, and the machine in section 3 Q5 of `docs/query-locking.md`. Run the benchmark also at the commit before T01 (use a temporary worktree and remove it) and record before and after.
6. Rewrite `docs/query-locking.md` sections 2 to 4 for what T01 to T03 built. T42 recounts the inventory.

## Tests

- Two-connection tests: a note on an existing Contact commits while another transaction holds the Org; a Hub user's chat request too; two first notes for one person create one Contact and count once; a note and a chat request for one person do not deadlock (20 repeats).

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- Daily caps stay exact.
- `make test` passes.

## Carried over
