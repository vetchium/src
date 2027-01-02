# T07 Admin API: Hide, restore, and delete Openings

## Requirements

MOD-OPN-001 to MOD-OPN-007, MOD-GEN-003, MOD-DEC-001.

## Guides

`go.md`, `backend.md`, `database.md`, `openings.md`, `hiring-pipeline.md`,
`marketplace.md`, `moderation.md`.

## Exemplars

- `backend/handlers/orgs/applications/transitions.go`: `LockOrgApplicationForWrite`.
- `MarkClosedOpeningApplicationsNotProgressing` in
  `org_application_transitions.sql`, and `applicationchanges`.
- `backend/internal/workers/expire_application_offers.go`.

## Steps

1. Filter hidden Openings in `public_org_openings.sql`, `opening_search.sql`,
   the quote target read, and `hubapply`.
2. List every caller of a lock on an Opening or an application:
   `backend/handlers/orgs/{openings,pipelines,applications,engagements,work}`,
   `backend/internal/{huboffer,hubinterview,hubconsent,hubwithdraw,providerwork}`.
   Return `moderation_hidden_at` from each lock query and refuse there. Write the
   list under `## Notes`. `hubwithdraw` does not refuse.
3. The three effects in `backend/internal/moderation`. Record history and the Hub
   projection through `applicationchanges`, with an actor for an administrator;
   add the history actions that this needs.
4. `expire-application-offers` skips hidden Openings; restore shifts
   `respond_by`.
5. The label on the Org's detail and list; `opening_hidden` for the applicant;
   `deleted` on each response that carries the Opening's title.
6. Update `openings.md` (OPN-CNT-005, Lifecycle) and `hiring-pipeline.md`
   (States) to name the freeze.

## Tests

Integration tests: one test for each lock path of step 2 on a hidden Opening,
withdraw while hidden, an offer whose deadline passes while hidden and its new
deadline after restore, expiry while hidden, delete from each state with
applications in each state, a pending request at delete, search and quote reads.

## Checks

`make sqlc`, `make sql-check`, `make test-go`, `make test-go-static`,
`make test-go-lint`, `make fmt`.

## Acceptance

- No Org or provider write succeeds on a hidden Opening but a duplicate.

## Carried over

From T01: Opening objects carry `deleted` (`OrgOpening`, `OrgOpeningSummary`,
`WorkOpening`); flat rows with `opening_title` carry `opening_deleted`
(`MyApplication`, `ActivityStatementItem`, `HubApplicationChangedPayload`).
`OrgOpeningSummary` has `hidden`. Problems: `orgsproblem.OpeningHiddenError`
and `hubproblem.OpeningHiddenError`. The Org problem is in `WorkRejections`,
and the Hub one in the offer, interview, and consent command rejections.

From T06: `internal/moderation/decide.go` holds the locked check, the
`transitions` map, and the one write (`RecordModerationDecision`, which ends the
reports, writes the notice and audit, and clears `current_decision_id` when the
status becomes `visible`). Add the Opening effect to `effects` there; a type
without one answers `moderation-state-conflict`. Routes and handlers exist in
`handlers/admin/moderation/decisions.go`. `postread.Labels` builds the
`moderation` label. Lock the case first, then the content.

From T02: `org_openings.moderation_hidden_at` and `moderation_deleted_at`
(deleted needs hidden; a draft or discarded Opening cannot be hidden).
`hub_application_projections.opening_deleted` exists; no query writes or reads
it yet.
