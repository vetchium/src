# T01 Contracts: Declare reports, moderation cases, and decisions

## Requirements

MOD-RSN-001 to MOD-RSN-004, MOD-REP-001 to MOD-REP-008, MOD-PRM-001,
MOD-CAS-001 to MOD-CAS-006, MOD-DEC-001 to MOD-DEC-003, MOD-PST-004,
MOD-PST-006, MOD-PST-007, MOD-OPN-003, MOD-OPN-004, MOD-OPN-006, MOD-OPN-007,
MOD-USR-002, MOD-USR-004, MOD-ORG-002. The API table of `BRIEF.md`.

## Guides

`typespec.md`, `authorization.md`, `federation.md`, `go.md`, `typescript.md`,
`moderation.md`.

## Exemplars

- `typespec/admin/hub-signup-domains/` (Admin operations and companions).
- `typespec/hub/posts/replies.*` (Hub operations); `typespec/federation/posts.*`
  (event payloads) and `typespec/federation/commands.*` (command kinds).
- `typespec/problem/admin/`, `typespec/problem/hub/`, `typespec/problem/orgs/`.

## Steps

1. `typespec/common/moderation.{tsp,go,ts}`: `ModerationReasonCode` (format
   `^V[0-9]{3}$`, known values), its groups, which codes a reporter may use,
   `ModerationLabel` (`reason_code`, `author_text?`, `decided_at`), and the
   lengths 1,000 and 2,000.
2. `typespec/hub/moderation/moderation.{tsp,go,ts}`: `ReportTarget` (a union on
   `type`), `ReportRequest`, and the operation `report`.
3. `typespec/admin/moderation/moderation.{tsp,go,ts}`: the ten Admin operations
   of `BRIEF.md`. `ModerationCase` has `case_id`, `version`, `state`, `status`,
   `target_type`, `target` (owner handle or Org domain, title or excerpt for a
   list row), `open_reports`, `total_reports`, `reason_codes`, `created_at`,
   `last_activity_at`. `GetModerationCaseResponse` adds `content` or `account`,
   `decisions`, `reports`, `allowed_actions`, and `next_pagination_key`.
4. The four permissions and three implications in
   `typespec/admin/authorization/types.{tsp,go,ts}`.
5. `typespec/federation/moderation.{tsp,go,ts}`: the command
   `hub-report-submit`, and the events `hub-reply-moderated` and
   `hub-account-moderated` with their payloads and `Validate`.
6. Problems: each new type of the API table, `hub-content-hidden`,
   `hub-opening-hidden`, `org-opening-hidden`, `org-admin-suspended`. Extend
   `hub-user-disabled` with `reason_code` and `author_text`; give
   `org-admin-suspended` the same fields. Add each to the operations that can
   return it.
7. `moderation?: ModerationLabel` on `Post`, `AuthorReply`, `Reply`, the own
   Article shapes, and the Org Opening detail; `hidden` on the Org Opening
   summary; `deleted` where an Opening's title shows after deletion;
   `opening_hidden` on `MyApplicationDetail`.

## Tests

Go and TypeScript tests for each request validator: every boundary of MOD-REP-003
and MOD-DEC-002, `V901` without text, an administrator-only code in a report,
each target type with a missing and an extra field, an unknown code on a
response. The permission implications in both languages.

## Checks

`make typespec-check`, `make test-go`, `make fmt`.

## Acceptance

- Each operation of `BRIEF.md` exists with exactly its problems.

## Carried over
