# Moderation brief

## Summary

A signed-in Hub user reports a post, reply, Article, Opening, Hub user, or Org.
Administrators of the tenant that holds the target see one case for it in the
Admin portal. They dismiss the reports, hide the content, delete hidden
content, or suspend the account. Separate permissions let a first layer hide
and a second layer delete. Hiding and suspending can be reversed.

## Questions and answers

| Question | Answer |
| --- | --- |
| Scope | Posts, replies, Articles, Openings, Hub users, Orgs. No automatic detection, messages, Listings, or domain blocking. |
| Takedown | Hide and delete are separate actions, for separate layers of administrators |
| Permissions | Three: moderate, delete, suspend. Delete works only on hidden content. |
| Suspended Hub user | Cannot sign in. Profile, posts, and replies are hidden until reinstated. Open applications are withdrawn for good. |
| Suspended Org | Cannot sign in |
| Hidden Opening | Off the Hub, and hiring on it is frozen |
| Deleted Opening | Closed, text cleared, applications end, normal retention |
| Appeals | Not in this build |
| Report | A reason code and an optional note |
| Who sees the reporter | Administrators who read reports. Never the author. |
| Messages about a decision | None by default. The administrator can choose to notify the author. The reporter is never told. |
| Author's view of hidden content | A label with the reason |
| Reason codes | The list in MOD-RSN-001, with copyright and off-topic |
| Without a report | An administrator opens a case by link, handle, or domain |
| Push, pull request, `make test` | Push each task, draft pull request, `make test` once in the last task |

## API

Each operation is `POST`. Each can return `invalid-json`, `validation-failed`,
and the sign-in problem of its portal. Each Admin operation can return
`admin-permission-required`.

| Operation | Permission | Request | Success | Problems |
| --- | --- | --- | --- | --- |
| `/api/hub/moderation/report` | Hub user | `target`, `reason_code`, `note?`, `Idempotency-Key` | `202` | `hub-report-target-not-found`, `hub-report-own-target`, `hub-report-limit-reached`, `hub-report-unavailable`, `idempotency-key-conflict` |
| `/api/admin/list-moderation-cases` | view | `state?`, `target_type?`, `reason_code?`, `status?`, `limit?`, `pagination_key?` | `200` | `invalid-pagination-key` |
| `/api/admin/count-moderation-cases` | view | none | `200` | none |
| `/api/admin/get-moderation-case` | view | `case_id`, `limit?`, `pagination_key?` | `200` | `moderation-case-not-found`, `invalid-pagination-key` |
| `/api/admin/open-moderation-case` | moderate or suspend | `reference` | `200` | `moderation-target-not-found` |
| `/api/admin/dismiss-moderation-reports` | moderate | `case_id`, `version`, `internal_note?` | `204` | `moderation-case-not-found`, `moderation-case-version-conflict`, `moderation-state-conflict` |
| `/api/admin/hide-content` | moderate | `case_id`, `version`, `reason_code`, `author_text?`, `internal_note?`, `notify?` | `204` | as dismiss |
| `/api/admin/restore-content` | moderate | `case_id`, `version`, `internal_note?`, `notify?` | `204` | as dismiss |
| `/api/admin/delete-content` | delete | as hide | `204` | as dismiss |
| `/api/admin/suspend-account` | suspend | as hide | `204` | as dismiss |
| `/api/admin/reinstate-account` | suspend | as restore | `204` | as dismiss |

Changed operations: `/api/hub/login`, `/api/orgs/login`, the author's reads
(MOD-PST-006), the author's writes (MOD-PST-007), and the hiring writes
(MOD-OPN-003, MOD-OPN-004).

## UI

The table "Portals" in `agent-guides/moderation.md`.

## Out of scope

MOD-GEN-006, and the demo video.
