# T11 Workers: Email moderation notices and purge old cases

## Requirements

MOD-DEC-003, MOD-NTC-001 to MOD-NTC-003, MOD-RET-001.

## Guides

`go.md`, `backend.md`, `database.md`, `writing.md`, `moderation.md`.

## Exemplars

- `backend/internal/workers/queue_hub_application_emails.go`.
- `backend/internal/email/renderer.go` and the templates
  `org-suspended.*` in `en-US`, `de-DE`, and `ta`.
- `backend/internal/workers/retain_records.go`.

## Steps

1. Add the kind `moderation-decision` to both outbox checks and the renderer, with
   templates for a Hub user and for an Org in each locale. Keep the translated
   code names of the emails in one place for each locale, with a test that every
   known code has a name.
2. `queue-moderation-emails` in `backend/internal/workers`: one notice in each
   commit, and for an Org one email for each active superadmin.
3. `purge-moderation-records` and `retention.moderationRecords` (`8760h`) in
   `appconfig` and every `config.json`.

## Tests

Integration tests: each action and target type, each locale, no superadmin, a
retry, no email without `notify`. Purge: an open case, a hidden target, a
suspended account, an old closed case, old `hub_sent_reports`.

## Checks

`make sqlc`, `make sql-check`, `make repository-json-check`, `make test-go`,
`make test-go-static`, `make test-go-lint`, `make fmt`.

## Acceptance

- No email holds words of the item, a reporter, or an internal note.

## Carried over

From T02: `moderation_notices` holds only `decision_id`; join the decision and
its case for the email. The purge has `moderation_cases_retention_idx` (closed,
status `visible` or `deleted`) and `hub_sent_reports_created_idx`; reports,
decisions, and notices cascade from the case. A hidden post that retention
purges leaves its case `hidden`, which the purge then keeps forever.

Decided: the purge joins a `hidden` case to its target and deletes the case when
the target row is missing or no longer hidden (MOD-RET-001). Widen
`moderation_cases_retention_idx` to fit. Test a hidden post that
`purge-hub-posts` retired and one that its author removed.

From T03: `DeleteHubSentReport` deletes one row by ID, for a refused report. The
purge needs its own query by age.

From T18: an email names a deleted Opening by `deletedOpeningTitles` in
`internal/email/renderer.go`, when `TemplateData.OpeningDeleted` is set. Use it
for a notice that names an Opening. `mailbox` in
`internal/workers/queue_hub_application_emails_integration_test.go` keeps sent
emails by recipient.

From T09: `internal/workers/suspended_accounts_integration_test.go` has
`suspendedUser`, which seeds a disabled user with its case and decision. The
config key `workers.withdrawSuspendedApplicationsTimer` is in every tenant
`config.json` and in both documents of `appconfig/config_test.go`.

From T10: an Org case's `owner_did` is the Org's DID. An Org's superadmins still
exist while it is `admin_suspended`; mail them whatever the `org_state`.
`internal/moderation/moderationtest` seeds an Org with one user and no password.
