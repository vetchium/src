# T02 Database: Store moderation cases, decisions, and hidden states

## Requirements

MOD-GEN-002, MOD-GEN-003, MOD-RSN-004, MOD-REP-005, MOD-REP-008, MOD-REP-009,
MOD-PRM-001, MOD-CAS-002, MOD-PST-001, MOD-PST-004, MOD-OPN-001, MOD-OPN-007,
MOD-USR-004, MOD-ORG-001, MOD-NTC-001, MOD-RET-001.

## Guides

`database.md`, `country-shards.md`, `authorization.md`, `moderation.md`.

## Exemplars

- `db/migrations/00001_init.sql`: `hub_posts`, `hub_reply_texts`,
  `hub_application_notices`, `admin_permission_catalog`. Edit this file in
  place: the product is not deployed.
- `backend/internal/db/queries/hub_application_notices.sql`.

## Steps

1. Add the four permissions and three implications to the catalog.
2. Add `hidden` to `hub_post_state` and `hub_reply_text_state`; extend the body
   checks so a hidden row keeps its body. Add `hidden_by_moderation boolean NOT
   NULL DEFAULT false` to `hub_post_replies`. Add `admin_suspended` to
   `org_state`. Add `moderation_hidden_at` and `moderation_deleted_at` to
   `org_openings` (deleted needs hidden).
3. Create `moderation_cases` (`case_id` UUIDv7, `target_type`, `target_key`,
   owner DID for a Hub user or an Org, `state`, `version`, `open_reports`,
   `total_reports`, `current_decision_id`, `created_at`, `last_activity_at`;
   unique on `target_type`, `target_key`, and the number), `moderation_reports`
   (one open report for each case and reporter, by a partial unique index),
   `moderation_decisions`, `moderation_notices`, `hub_sent_reports`, and
   `hub_suspended_accounts` (key: DID and the receiving number; handle, the
   account's own number, `suspended`, `version`). `target_key` is the post ID,
   the reply ID, `<org did>:<number>`, or the DID. Follow CS-TBL-001 to
   CS-TBL-005 for every table. Index the list order, the open cases, and the
   retention scan.
4. Queries in `backend/internal/db/queries/moderation.sql` for T03 and T04:
   insert a report with its case, the 24-hour count, list, count, get, reports
   page, decisions.
5. Extend the down section. Extend every `CASE`, `IN` list, and trigger that
   enumerates a changed enum. Search for `taken_down`, `'suspended'`, and
   `hidden_by_owner` in `backend/`, `db/`, and `playwright/`.

## Tests

Database integration tests: one case for concurrent first reports, one open
report for each reporter, a new report that opens a closed case, the cap, a
refused write with another number, and each new check constraint.

## Checks

`make sqlc`, `make sql-check`, `make migration-check`, `make test-go`,
`make test-go-static`. Milestone checks: `make -k -j4 test-static-ready`.

## Acceptance

- No existing test changes its expectation.

## Carried over

From T01: permissions are `admin:view_moderation`, `admin:moderate_content`,
`admin:delete_content`, `admin:suspend_accounts` (the last three imply view).
Action values: `dismiss_reports`, `hide`, `restore`, `delete`, `suspend`,
`reinstate`. Report states: `open`, `dismissed`, `actioned`. Decisions return
`decided_by_email`. `opening_deleted` exists on `HubApplicationChangedPayload`
and `MyApplication`, so the Hub application projection needs a column for it.
