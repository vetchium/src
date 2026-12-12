# T04 Hub: Search Hub users in one region

## Requirements

PST-SRC-001 to PST-SRC-006, PST-GEN-001, PST-RD-001, PST-RD-003,
PST-REL-008, PST-REL-009.

## Guides

`agent-guides/posts.md`, `backend.md`, `go.md`, `database.md`,
`federation.md`, `mesh-topology.md`, `verification.md`, `writing.md`. Read
`backend/AGENTS.md` and `backend/internal/db/AGENTS.md`.

## Exemplars

- Relay and peer handlers: `backend/handlers/mesh/listings.go`
  (`RelaySearchListings`, `PeerSearchListings`) and
  `backend/handlers/mesh/profile.go` (`RelayReadCards`, `PeerReadCards`,
  viewer homing check).
- Clients: `backend/internal/listingclient/client.go`,
  `backend/internal/profileclient/cards.go`.
- Hub handler that reads relationships for a list:
  `backend/handlers/hub/follows/` (`List`) and
  `backend/handlers/hub/blocks/` (`State`).
- Region catalog: `backend/cmd/hub-api/main.go` line ~59
  (`regions.Load(cfg.SignupRegionsFile)`).
- Routes: `backend/internal/routes/hub_routes.go`,
  `backend/internal/routes/mesh_routes.go`.
- Queries with `ILIKE`: `backend/internal/db/queries/admin_users.sql`.
- Schema: `db/migrations/00001_init.sql`, `CREATE TABLE vetchium.hub_users`
  (`handle`, `display_name`, `profile_alias`, `hub_user_state`).

## Steps

1. Schema: in `db/migrations/00001_init.sql` add an index on
   `vetchium.hub_users (lower(display_name), handle)` for the search keyset
   (PST-SRC-004), with its drop in the down section. Pre-production rules
   apply: edit the init migration, no `ALTER` migration.
2. Query `SearchHubUsers :many` in `backend/internal/db/queries/hub_profile.sql`
   (or a new `hub_user_search.sql`): active users only, viewer excluded,
   case-insensitive substring match on display name, handle, and active
   alias with `%`, `_`, `\` escaped (escape in Go or SQL, never interpolate),
   prefix rank 0 when any of the three starts with the query else 1, keyset
   `(rank, lower(display_name), handle) > (after...)`, order by the same,
   `LIMIT page_limit + 1` to report `has_more`. Return DID, handle, alias,
   display name, picture fields the cards read uses, rank, sort name. Run
   `make sqlc`.
3. A package `backend/internal/usersearch` (mechanism plus the local read):
   searches the local database, builds the position and opaque pagination
   key, and decodes it (`invalid-pagination-key` on a bad key).
4. Peer handler `PeerSearchUsers` (`POST /api/mesh/users/search`): verify the
   calling tenant homes the viewer (PST-RD-003) as `PeerReadCards` does, then
   run the local search. Relay handler `RelaySearchUsers`
   (`POST /mesh/users/search`): forward to the named tenant's peer. Add the
   client method beside the listing or profile client. Register both routes.
5. Hub handler `hubfollows.SearchUsers` (`POST /api/hub/users/search`):
   refuse a `region` not in the catalog with `validation-failed` naming
   `region`; for the session's region search the local database; else call
   the relay with the viewer's DID and handle and a 2-second deadline
   (`fanout.DefaultDeadline`); a relay error, timeout, or unusable answer
   returns `hub-user-search-unavailable`. Then read the viewer's
   relationship rows and copies for the returned DIDs in one query (add a
   batch query if none exists; never loop) and fill `relationship` with
   PST-REL-009 semantics (`rejected` reads as `none`). Picture URLs follow
   whatever `read-cards` returns for local and remote users. Register the
   route behind Hub auth.
6. Check `make test-go-static` (`singlecommit`): the handler commits
   nothing.

## Tests

- Integration test (scratch database) for `SearchHubUsers`: substring in
  name, handle, and alias; case-insensitive (including a non-ASCII letter);
  `%`, `_`, `\` match literally; prefix matches before others; viewer and
  non-active users left out; keyset pages with ties on display name are
  complete and never repeat a user; `has_more`.
- Unit tests for key encoding and decoding, including a tampered key.
- Handler tests where the package has a handler test pattern: unknown
  region, unavailable relay, remote success with relationship fields.

## Checks

`make sqlc`, `make sql-check`, `make migration-check` if separate,
`go test ./...` in `backend`, `make test-go`, `make test-go-static`,
`make test-go-lint`, `make test-go-vuln`, `make fmt`, `git diff --check`.

## Acceptance

- One local statement per page; one relay call per remote page; one batch
  read for relationships.
- No DID reaches the browser; the peer serves only viewers homed by the
  caller.

## Carried over
