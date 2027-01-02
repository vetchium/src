# T04 Admin API: List, read, and open moderation cases

## Requirements

MOD-PRM-001, MOD-PRM-002, MOD-CAS-001 to MOD-CAS-007, MOD-REP-009.

## Guides

`go.md`, `backend.md`, `database.md`, `authorization.md`, `object-storage.md`,
`builds.md`, `ui.md` (security headers), `moderation.md`.

## Exemplars

- `backend/handlers/admin/hubsignupdomains/hub_signup_domains.go`: list with a
  signed pagination key, write with audit.
- `backend/internal/postread/postread.go` and `articles.go`: the words and images.
- `backend/cmd/orgs-api`: a process that signs media.
- `hub-ui/vite.config.ts` with `portal-ui/src/security-headers.ts`.

## Steps

1. `backend/handlers/admin/moderation/`: `cases.go` (list, count, get) and
   `open.go`. Routes in `backend/internal/routes/admin_routes.go` with
   `RequireAdminPermission`. `open-moderation-case` accepts either of two
   permissions: add a small middleware for "any of", beside the existing one.
2. Parse `reference` with one pure function: the Hub URLs of the Portals in
   `hub-ui/src/app/App.tsx`, a bare handle or alias, and a bare domain. Accept
   only the host of `hubAPIServer.publicBaseURL`.
3. Read the target by the case, in any state, with its own queries. Never reuse
   a query that filters on `live` by dropping its filter.
4. Give admin-api the object storage client. Mount the two S3 secrets and the
   `seaweedfs` dependency in `docker-compose.json`, `docker-compose-ci.json`,
   the four production stacks, staging `region.json`, and
   `deploy/profiling/region.json`. Update the SeaweedFS client lists in
   `deploy/production/README.md` and `object-storage.md`.
5. The Admin portal is one image for every region with `runtime-config.sh`. Let
   its CSP name its own region's media origin at container start. Keep every
   other directive.

## Tests

Unit tests of the reference parser with each URL form, an alias, another host,
and junk. Integration tests: list order, each filter, a page key with other
filters, each permission, removed and edited content, another tenant's handle.

## Checks

`make test-go`, `make test-go-static`, `make test-go-lint`,
`make repository-json-check`, `make admin-ui-check`, `make fmt`.

## Acceptance

- An administrator without `admin:view_moderation` gets
  `admin-permission-required` from each read.

## Carried over

From T01: wire types are in `typespec/admin/moderation`. `open-moderation-case`
is declared with the new extension `x-vetchium-required-any-permission`.
`GetModerationCaseResponse` arrays are never null, and `CaseContent.images` is
`[]` for content without images.

From T02: `ListModerationCases`, `CountOpenModerationCases`,
`GetModerationCase`, `ListModerationReports`, and `ListModerationDecisions`
exist. Case rows have `owner_did` and `target_key` but no handle, domain, title,
or excerpt. `EnsureModerationCase` writes a closed case without reports and no
audit event, so `open-moderation-case` must audit in the same transaction.

From T03: `backend/internal/moderation` has `Target`, `OpeningKey`,
`FindReportable` (visible targets only, so `open-moderation-case` needs its own
reads), and `SubmitReport`. `backend/internal/moderation/moderationtest` seeds
Hub users, posts, Articles, replies, Orgs, and Openings for database tests and
removes their cases.
