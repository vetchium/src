# T01 Database: Lock Org, Hub user, and post rows without blocking child inserts

## Requirements

Q2, Q3, Q6 of `docs/query-locking.md`.

## Guides

`country-shards.md`, `database.md`, `posts.md`

## Exemplars

`SetOrgCompanyDetails` and `LockHubSubscriptionForChange` already use `FOR NO KEY UPDATE`.

## Steps

1. In `backend/internal/db/queries/*.sql`, change each `FOR UPDATE` on `orgs` to `FOR NO KEY UPDATE` (the 14 queries of section 6 of the document). First confirm the table of counted inserts in Q2 still holds.
2. Write the concurrency test of Q3 first, against the old lock: a password change that deletes sessions, and a concurrent session insert through `CreateHubSession`, `CompleteHubTOTPLogin`, and `CompleteHubRecoveryCodeLogin`, never leave a live session made with the old credential.
3. Change `FOR UPDATE` on `hub_users` to `FOR NO KEY UPDATE` in the credential, profile, and picture queries and in `vetchium.enforce_hub_profile_entry_limit`. Keep the stronger lock where the statement changes `email_address`, `email_digest`, `handle`, or `profile_alias`.
4. Read `ListRemovedHubPostsForCleanup` and the cleanup job. Write a test in which a reply commits after the removal of its post and the cleanup still removes it. If it passes, change `EditHubPost`, `RemoveHubPost`, `RemoveHubRepeat`, and `GetHubPostQuoteRefForRemoval` to `FOR NO KEY UPDATE`. If it cannot pass, fix the cleanup, not the test.
5. Update the comment on `vetchium.org_seats_in_use`. Add the lock-mode rule to `database.md`: a parent row that only guards non-key changes or counts is locked `FOR NO KEY UPDATE`.

## Tests

- For each of the three tables, a two-connection integration test in `backend/internal/db`: while one transaction holds the lock, an insert with a foreign key to the row commits, and a second holder waits.
- Seat, Opening quota, Contact, and profile entry limits stay exact under two concurrent requests.

## Checks

BRIEF "Common rules".

## Acceptance

- No `FOR UPDATE` remains on `orgs`, `hub_users`, or `hub_posts` without a reason in the query comment.

## Carried over
