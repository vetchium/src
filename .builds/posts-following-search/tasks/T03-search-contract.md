# T03 TypeSpec: Add the Hub user search contract

## Requirements

PST-SRC-001, PST-SRC-002, PST-SRC-005, PST-SRC-006, PST-RD-003,
PST-OWN-004 (no DID to the browser), PST-REL-009.

## Guides

`agent-guides/typespec.md`, `posts.md`, `federation.md` ("Reads and
privacy"), `go.md`, `typescript.md`, `verification.md`, `writing.md`. Read
`typespec/AGENTS.md`.

## Exemplars

- `typespec/hub/profile/cards.tsp` with `cards.go`, `cards.ts`,
  `cards_test.go`, `cards.test.ts`: portal op, relay op
  (`/mesh/profile/read-cards`), peer op (`/api/mesh/profile/read-cards`),
  viewer DID and handle on the peer request.
- `typespec/orgs/marketplace/federation.tsp`: `RelaySearchListingsRequest`
  (relay request naming one `tenant`), `ListingSearchPosition` (composite
  keyset position), `PeerSearchListingsRequest`/`Response`.
- `typespec/hub/blocks/blocks.tsp` `RelationshipState` (reuse its fields or
  the model itself for the result's relationship).
- `typespec/hub/follows/follows.tsp` for the follows namespace and route
  style; `typespec/problem/hub/follows.tsp` for problem declarations.
- `typespec/common/pagination` for `PaginationKey` and limit rules.

## Steps

1. Create `typespec/hub/follows/search.tsp` with `.go` and `.ts`
   companions and import it from `typespec/hub/hub.tsp`:
   - `SearchUsersRequest`: `region` (the tenant ID type from
     `typespec/directory`), `query` (string, `@minLength(2)`
     `@maxLength(64)` in code points after trimming), `limit?` (default 20,
     maximum 50), `pagination_key?`. `Normalize` trims `query`. `Validate`
     names `region`, `query`, `limit`, `pagination_key`; refuses U+0000 in
     `query`; counts code points, not bytes.
   - `SearchedUser`: `handle`, `alias?`, `display_name`, `picture_url?`,
     `relationship` (`RelationshipState` from `hub/blocks`, or its four
     fields `follow`, `blocked`, `muted`, `blocked_by_them`).
   - `SearchUsersResponse`: `users` (required array, `[]` when empty),
     `next_pagination_key?`.
   - Op `POST /api/hub/users/search` returning `200`, `400`
     `validation-failed`, `400` `invalid-pagination-key` (match how other
     Hub lists declare it), `401`, and `503`
     `hub-user-search-unavailable`.
   - Mesh models: `UserSearchPosition` (prefix rank, lowercased display
     name, handle), `PeerSearchUsersRequest` (viewer DID, viewer handle,
     `query`, `limit`, `after?` position), `PeerSearchedUser` (DID, handle,
     alias, display name, picture URL, its position),
     `PeerSearchUsersResponse` (`users`, `has_more`),
     `RelaySearchUsersRequest` (`tenant`, `search`). Ops `POST
     /mesh/users/search` (relay) and `POST /api/mesh/users/search` (peer),
     declared like the read-cards relay and peer ops.
   - Keep the `pagination_key` an opaque encoding of the position; state in
     a comment that the browser never sees a DID.
2. Add `hub-user-search-unavailable` (`503`, title "The region did not
   answer") to `typespec/problem/hub/follows.tsp` with `.go` and `.ts`.
3. Add every new `.ts` file to the `exports` map of `typespec/package.json`.
4. Format with `npx tsp format`.

## Tests

- `typespec/hub/follows/search_test.go` and `search.test.ts`: normalization
  on a copy (original unchanged), `query` of 1, 2, 64, 65 code points
  (including multi-byte letters), whitespace-only, U+0000, missing and
  malformed `region`, `limit` 0, 1, 50, 51, malformed `pagination_key`, and
  combinations; peer request validation the same way.
- Problem catalog tests that list every Hub problem, if any exist, include
  the new type.

## Checks

`make typespec-check`, `make test-go` (companions changed), `make fmt`,
`git diff --check`.

## Acceptance

- `.tsp`, `.go`, and `.ts` agree on names, optionality, defaults, limits,
  statuses, and problems.
- No DID in any portal-facing model.

## Carried over
