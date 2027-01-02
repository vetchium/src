# T09 Admin API: Suspend and reinstate Hub users

## Requirements

MOD-USR-001 to MOD-USR-007, MOD-DEC-001, MOD-GEN-003.

## Guides

`go.md`, `backend.md`, `database.md`, `country-shards.md`, `federation.md`,
`hub-profile.md`, `posts.md`, `hiring-pipeline.md`, `moderation.md`.

## Exemplars

- `backend/internal/hubfollows/events.go`: `RegisterShardDestination`.
- `DisableAdminUser` in `backend/internal/db/queries/admin_users.sql`.
- `backend/internal/workers/queue_hub_message_emails.go`: the drop that lacks an
  audit event.
- `EnableFederationCommands` in `backend/cmd/workers/main.go`: the sender.

## Steps

1. The effects in `backend/internal/moderation`, with the operations
   `suspend-account` and `reinstate-account` for a Hub user.
2. `login.go`: read the current decision for the two fields. Check the TOTP step,
   remembered sessions, reauthentication, and forgot password.
3. `hub-account-moderated`: one event for each number of the country table, its
   receiver in a new package `backend/internal/hubaccounts`, registered in
   `eventkinds/registry.go`.
4. Filter `hub_suspended_accounts` in the reply reads and the Timeline's Repeat
   entries.
5. Read every query on `hub_users`, `hub_posts`, `hub_articles`, and
   `hub_reply_texts` that another user or a mesh peer reaches, and confirm that
   it needs an active owner. Write the list under `## Notes`.
6. The job `withdraw-suspended-applications` in `backend/internal/workers`, with
   its timer in every `config.json`. It reads open rows of
   `hub_application_projections` of disabled users.
7. Audit the dropped notice in `queue_hub_message_emails.go` and check
   `queue_hub_application_emails.go` and the subscription notices for the same
   fault. Remove that item from `docs/todo.md`.

## Tests

Integration tests: suspend ends sessions, an open TOTP challenge, and a reset
token; the wrong password does not reveal the suspension; each read of MOD-USR-003;
an older event after a newer one; replies in another number; reinstatement;
the withdraw job with a retry, an application that changes state meanwhile, and a
user reinstated before the run; a dropped notice does not stop its queue.

## Checks

`make sqlc`, `make sql-check`, `make repository-json-check`, `make test-go`,
`make test-go-static`, `make test-go-lint`, `make fmt`.

## Acceptance

- A suspended user's token fails on its next request.

## Carried over

From T01: `hubproblem.HubUserDisabledDetails` adds `reason_code` and
`author_text` to `hub-user-disabled`; the plain `HubUserDisabledError` is still
what `login.go` returns. The event is `federation.HubAccountModeratedPayload`
with aggregate `hub_account_moderation`.

From T08: a new problem that crosses tenants as a command refusal must also be
in the initiator's pass-on list (`handlers/orgs/work/write.go`,
`handlers/hub/applications`), or the browser gets 500. A handler integration
test does not see this; a Playwright test across regions does. The shared
volumes of the CI stack keep an old schema after an edit of
`00001_init.sql`: recreate them before the specs.

From T02: `hub_suspended_accounts` is keyed by (`hub_user_did`, receiving
`country_shard_id`), with `handle`, `account_country_shard_id`, `suspended`, and
`version`. It has no foreign key; decide what `hub-account-deleted` does to it.

Decided: `hub-account-deleted` does not change `hub_suspended_accounts` in this
build. Account deletion is not built; T17 records this in `docs/todo.md`.

From T06: add suspend and reinstate to the `transitions` map in
`internal/moderation/decide.go`; accounts have no entry in `effects`, which
`decide` uses for every action but dismiss, so add their effect too.

From T07: an `effect` now receives the whole `Decision` (action, admin user,
tenant), not only the action.

From T18: `hub-reply-moderated` has its own watermark, apart from edit and
removal. Share a watermark only when one event ends what the other projects. The
fan-out job (`fan_out_hub_posts.go`) also handles a hidden post; check what it
must do for a suspended author, since reinstatement adds no entry.
