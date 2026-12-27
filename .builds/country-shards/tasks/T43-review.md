# T43 Review: Fix the findings of the branch review

## Requirements

All, and both source documents.

## Guides

`country-shards.md`, `review.md`, `writing.md`, `verification.md`

## Exemplars

`git diff main...HEAD`.

## Steps

1. Review the branch against both documents and `country-shards.md` in four passes by separate reviewers: backend and SQL; federation and security; portals and tests; docs and leftovers. Write each finding to Notes.
2. Fix them, run the checks, and repeat with new reviewers until one round has no finding.
3. Run all of `make test` on the final state.

## Tests

- `make test`.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- The last round of reviewers has no finding.
- The build directory is gone.

## Notes

Round 1 is finished: all five reviewers reported. Every finding of A, B and C
is fixed.
Next: run the full suite, then start round 2 with new Opus reviewers.

"Read" means that the main session also confirmed the code path by reading.
Nothing was reproduced in a running stack, except A8's JSON decoding, which a
reviewer proved with a throwaway unit test.

### A. Backend

1. FIXED 25594347. (read) `workers/trim_hub_timelines.go` `trimOverLimitTimelines`: 100 pages a run, the cursor restarts, so readers after the first 10,000 are never trimmed. Drain to the end as `main` did. Use one ordered pass that returns `(reader, country_shard_id)`; this also removes `ListOverLimitHubTimelineShards`, which reads the whole table (minor finding).
2. FIXED 25594347. (read) `maxDrainBatches` in `retain_records.go`, `purge_hub_posts.go`, `reap_hub_relationships.go`, `trim_hub_timelines.go`: 100,000 rows per step and run. `main` had no cap. Drain until no number returns a full batch; keep the rotation between numbers.
3. FIXED 890994ae. (read) `workers/fan_out_hub_posts.go`: one transaction for up to 100 posts can deadlock with `settle` in `hubfollows.go` and holds share locks on copies until commit. Commit after each post; keep the oldest/newest choice.
4. FIXED 30e448b2. (read) `db/global-migrations/00001_init.sql` `org_domains`: `ResolveOrgSignInDomain` filters on `domain` only and both indexes are partial. Add a plain index on `(domain)`.
5. FIXED 19b84f92. (read) `federation/events/deliverer.go` `claim`: `ListDueFederationOutboxShards` groups the whole due backlog for every 100 events. List the numbers once per run and rotate; put `country_shard_id` first in `federation_outbox_due_idx`.
6. FIXED 19b84f92. (read) `agencycontacts.go` `accountDeletedOrigin`: between two numbers of one tenant the notice is refused for good. Name the Hub user as origin; when that row is gone, accept a notice of the own outbox if the tenant holds the source number. Test with two numbers.
7. FIXED 1271699a. (read) `handlers/hub/auth/signup.go` `findRegisteredAccount`: a local account skips the directory call, so timing shows that the account exists. Skip the lookup when the country is not admitted; otherwise always make the directory call. Correct GU-SIG-002.
8. FIXED 19b84f92. (read; also on `main`, but it defeats CS-MSG-003) `hubreplies.PayloadOrigin` and `agencycontacts.payloadField` read a map with exact keys, the handler reads a struct that ignores key case. A tenant can pass the origin check as its own user and act as another. Read the origin from the same decoded struct. Test each kind.
9. FIXED 19b84f92. (read; also on `main`, same reason) The watermark keys have no origin, so a tenant can supersede another user's later events with a high version. Add the origin account to the key of both watermark tables; correct `federation.md` and `posts.md`.
10. FIXED 19b84f92. `federation/events/receiver.go`: an event to an account does not check that the tenant holds the destination number (`destinationHeld`, `destinationErr`). Check it for both forms, and in `deliverLocally`.
11. FIXED 3ce20269. (read) `handlers/mesh/posts.go` `peerViewer`: with a hanging directory the 5 s timeout exceeds the caller's 1.8 s. Use the stored entry first, after confirming that no read uses the handle.
12. FIXED 19b84f92 (confirmed by a test). Unproven: `UpsertOrgEngagementProjection` does not compare `consumer_org_did` on conflict. Check it.
13. FIXED 043dfcbd. Delete `Table.ForCountry` in `countryshards/table.go`; only a test calls it.

14. FIXED 447bafc6. (read) `handlers/mesh/profile.go` `PeerReadProfile` and `blocks.go` `PeerCheckBlock` resolved the viewer's handle first, so a hanging directory used up the caller's deadline. Both use `peerViewer`; nothing behind them reads the handle.

### B. Portals and tests

1. FIXED 4944139d. `degraded/directory-down.spec.ts:452`: the test sends `alias`, the contract has `profile_alias`, so it cannot fail. Use `hub.setAlias({ profile_alias })`; assert no success while down and success after the start.
2. FIXED 4944139d. `api/global-directory.spec.ts:1415`: races with the `gone` row that `countryShardID("gone")` in `lib/admin-db.ts` inserts. Ignore tenants outside the CI table.
3. FIXED 78a3df8d. `hub-ui/src/pages/OpeningSearchPage.tsx:426`: a failed "Try again" removes the results. Keep them, show the error above with a retry. Move the focus when the alert goes away.
4. FIXED 78a3df8d. CS-LOG-006 question in hub-ui and orgs-ui (en, de, ta): ask for the country chosen at signup.
5. FIXED 78a3df8d. `CompleteSignupPage.tsx:55`: link to `/login` without the unused parameters; correct its spec.
6. FIXED 78a3df8d. Picker leftovers: comments in both `api/client.ts:36,39` and `portal-ui/src/region-selection.ts:55`; `/login?region=` in six specs.
7. FIXED 78a3df8d. Missing browser tests: the Org typeahead note (OPN-SRCH-010), Orgs forgot password without a directory, the Orgs provider search warning.
8. FIXED 4944139d. `api/hub-subscriptions.spec.ts:165`: a worker may take a step, so the count of `hub-api` audit events differs. Count distinct actions from either source.
9. FIXED 4944139d. `degraded/country-copy.spec.ts`: rename `mexico` and `states`; they hold `MY` and `SG`.

### C. Documents and deployment

1. FIXED 5e660fd7. (read) Old model in `glossary.md:11,21`, `federation.md:31,59-67,532`, `hub-signup.md:198-211`: a number moves, not an account.
2. FIXED 2668e09d. (read) `deploy/production/README.md`: state the order coordinator, apply, check, regions, portals, because `HealthGate` keeps the APIs unhealthy without the table. Add the steps to add a country. Line 40 is false for a first deploy. Lines 10-11 miss `workers` and the coordinator.
3. FIXED 5e660fd7. `hub-signup.md:55`: name the accepted weakness of the lookup (design section 6).
4. FIXED 5e660fd7. `docs/shard-design/README.md:387,392`: the same bullet twice.
5. FIXED 5e660fd7. `profiling.md:70` misses the `contention` command. `profiling.md:185`, `README.md:119`, `profiling-seed/config.go:26`: only the seeded accounts use two numbers.
6. FIXED 5e660fd7. `playwright.md:62` and `ui.md:129` describe the removed picker.
7. FIXED 7b65abf3. Stale region text in `typespec/orgs/auth/login.tsp:68` and `typespec/problem/{hub,orgs}/signup.*`.
8. FIXED 5e660fd7. `docs/todo.md:111`: one event for each `country_shard`, not tenant.
9. FIXED 2668e09d. `Tiltfile`: add `global-country-shards-apply` and `-check`.
10. FIXED 5e660fd7. `docs/query-locking.md:195`: apply and chat include repeats that end early, and the sign-in row mixes two requests. Say so. It cites commit `69ee4328`, which a squash merge loses.
11. FIXED 2668e09d. `deploy/staging/README.md`: an existing staging database needs `make staging-clean` once.
12. FIXED 5e660fd7. Add to `docs/todo.md` (on `main`, not fixed here): a second `CreateOrgSignupRequest` replaces the id that a completion in progress needs, so that signup gets stuck.

### Judged, no change

The pause of 30 s, pending local commands, the `pending_change` claim, the email
that names country and location, retries for a deleted account, and the lookup
rate limits follow the design.

## Carried over
