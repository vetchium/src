# T03 Hub API: Report content and accounts across regions

## Requirements

MOD-GEN-001 to MOD-GEN-004, MOD-RSN-003, MOD-REP-001 to MOD-REP-009.

## Guides

`go.md`, `backend.md`, `database.md`, `federation.md`, `country-shards.md`,
`posts.md`, `moderation.md`.

## Exemplars

- `backend/internal/hubreplies/hubreplies.go` and
  `backend/handlers/hub/posts/replies.go`: a command with a `Prepare` hook, a
  cap, and a parent author read from the post owner's tenant.
- `backend/internal/hubwithdraw/hubwithdraw.go`: an Org as authority.

## Steps

1. New package `backend/internal/moderation`: the target lookup that says
   whether a target is visible, and `SubmitReport` that inserts the report and
   the case in the caller's transaction.
2. New package `backend/internal/hubreports`: the handler of `hub-report-submit`
   and its `Prepare` hook. Register it in
   `backend/internal/federation/commandkinds/registry.go`.
3. `backend/handlers/hub/moderation/report.go`: resolve the owner, refuse the
   reporter's own target before any command, send, and map the outcomes.
4. Register the route in `backend/internal/routes/hub_routes.go`. Reports of the
   same tenant take the same path in process.

## Tests

Unit and integration tests: each target type, local and remote; own target; a
missing, removed, hidden, or unpublished target; a second open report; the 21st
report; a replay; an authority that does not answer; no note in a log or audit.

## Checks

`make test-go`, `make test-go-static`, `make test-go-lint`, `make fmt`.

## Acceptance

- The author's tenant stores the reporter; no response to the author names one.

## Carried over

From T01: `federation.HubReportSubmitPayload` also has `reporter_hub_user_did`,
because the command envelope names no initiator DID. The handler must check
that this DID is homed at the sending tenant, as `hub-apply` does, else
`initiator-mismatch`. Request types are in `typespec/hub/moderation`
(`ReportTarget` is a flat struct with pointers; call `Normalize`). Problems are
`hubproblem.ReportTargetNotFoundError`, `ReportOwnTargetError`,
`ReportLimitReachedError`, `ReportUnavailableError`.

From T02: `moderation.sql` has `InsertHubSentReport` (reporter's number; zero
rows is the cap; `sent_report_id` can be the operation ID; no delete query yet),
then in the owner's number `EnsureModerationCase`, `LockModerationCase` (returns
`status`), and `AddModerationReport` (the caller names the audit actor, source,
and idempotency key). `target_key` is the post or reply ID,
`<org did>:<opening number>`, or the DID. The queries do not check that the
target is visible.
