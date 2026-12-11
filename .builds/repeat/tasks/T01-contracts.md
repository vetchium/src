# T01 Contracts: Add Repeat, undo-repeat, repeat counts, and the repeat events

## Requirements

PST-RPT-001, PST-RPT-003, PST-RPT-004, PST-RPT-005, PST-RPT-007,
PST-RPT-008, PST-RPT-009, PST-RPT-013, PST-RPT-014

## Guides

`agent-guides/typespec.md`, `agent-guides/go.md`,
`agent-guides/typescript.md`, `agent-guides/posts.md`, `typespec/AGENTS.md`
if present

## Exemplars

- `typespec/hub/posts/quotes.tsp`, `quotes.go`, `quotes.ts`,
  `quotes_test.go`, `quotes.test.ts` (`createQuote` with its idempotency
  extensions, request validation)
- `PostEmbed` in `quotes.tsp`: a union discriminated on one field, each
  variant narrowed to its member
- `typespec/problem/hub/posts.tsp` and its companions:
  `hub-post-quote-refused`
- `typespec/federation/posts.tsp`: `HubPostQuotedPayload`,
  `HubPostUnquotedPayload`, and their kinds in `posts.go`, `posts.ts`, and
  the tests

## Steps

1. `typespec/hub/posts/posts.tsp`: add `repeat_count: int32` to
   `EmbeddedPost` after `quote_count`. Add `model RepeatedBy { handle:
   Vetchium.Hub.HubHandle; repeated_at: utcDateTime; }`. Add
   `viewer_repeated: boolean` and `repeated_by?: RepeatedBy` to `Post`, with
   doc comments citing PST-RPT-008 and PST-RPT-013. Update `posts.go`,
   `posts.ts`, and their tests.
2. Add `typespec/hub/posts/repeats.tsp`, `repeats.go`, `repeats.ts`,
   `repeats_test.go`, and `repeats.test.ts`. Define:
   - `RepeatPostRequest { owner: Vetchium.Hub.Profile.ProfileAddress;
     post_id: PostID; }`
   - `RepeatPostResponse { repeat_post_id: PostID; }`
   - `UndoRepeatRequest { post_id: PostID; }`
   - `interface RepeatOperations` at `@route("/api/hub/posts")`, tagged
     `Hub posts`, with two operations:
     - `/repeat`: idempotency extensions as `createQuote`. It answers `201`
       or `200` with `RepeatPostResponse` and `Cache-Control: no-store`, or
       `PostErrors`, `IdempotencyKeyConflictErrorResponse`,
       `HubPostNotFoundErrorResponse`, `HubPostRepeatRefusedErrorResponse`,
       `HubPostUnavailableErrorResponse`, or
       `HubPostLimitReachedErrorResponse`.
     - `/undo-repeat`: answers `204` or `PostErrors`.

   Import the file wherever `quotes.tsp` is imported.
3. `typespec/problem/hub/posts.tsp` and its companions: add
   `hub-post-repeat-refused` (`403`), modeled on `hub-post-quote-refused`.
4. `typespec/hub/posts/mesh.tsp` and its companions:
   - Omit `viewer_repeated` and `repeated_by` from `MeshPost` too.
   - Add `model MeshRepeatItem { repeat_post_id: PostID; created_at:
     utcDateTime; original_owner_hub_user_did: Vetchium.Hub.HubUserDID;
     original_owner_handle: Vetchium.Hub.HubHandle;
     original_owner_tenant_id: Vetchium.Directory.TenantID;
     original_post_id: PostID; }`.
   - Replace `MeshListPostsResponse.posts` with `items: MeshPostListItem[]`.
     `MeshPostListItem` is `MeshPostListItemPost { type: "post"; post:
     MeshPost; }` or `MeshPostListItemRepeat { type: "repeat"; repeat:
     MeshRepeatItem; }`, discriminated on `type`.
5. `typespec/federation/posts.tsp` and its companions: add
   `HubPostRepeatedPayload { original_post_id; repeat_post_id;
   repeater_hub_user_did; repeater_handle; created_at }` and
   `HubPostUnrepeatedPayload { original_post_id; repeat_post_id;
   repeater_hub_user_did }`. Add the kinds `hub-post-repeated` and
   `hub-post-unrepeated`. Document the aggregate, version, shared
   watermark, and origin from PST-RPT-007.
6. `typespec/federation/follows.tsp` and its companions: add
   `model HubTimelineRepeatOf { owner_hub_user_did; owner_handle;
   owner_tenant_id; post_id }` and `repeat_of?: HubTimelineRepeatOf` on
   `HubTimelinePostAddedPayload`, citing PST-RPT-009.
7. Keep every consumer compiling with no behavior change:
   - The mesh list relay in `backend/handlers/mesh/posts.go` wraps each post
     as a `post` item.
   - The hub-api caller of `/mesh/posts/list` (`backend/internal/postsclient`
     and `backend/handlers/hub/posts/posts.go` `List`) reads the `post`
     items and ignores `repeat` items until T07.
   - Go zero values cover `repeat_count` and `viewer_repeated` until T04.
   - Update the TypeScript users of `Post` in `hub-ui/` and `playwright/`
     (fixtures, helpers) to satisfy the type.

## Tests

- Companion tests in `repeats_test.go` and `repeats.test.ts`: validation of
  `owner`, a malformed `post_id`, and a missing field.
- `typespec/federation/posts_test.go` and `posts.test.ts`: the two new kinds.
- `typespec/hub/posts/mesh` tests, where present: the item discriminator.

## Checks

- `make typespec-check`
- `make test-go`, `make test-go-static`
- `make hub-ui-check`, `make playwright-check`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- The OpenAPI output lists `/api/hub/posts/repeat` and
  `/api/hub/posts/undo-repeat` with the problems above.
- No handler serves the new operations yet. Contract coverage lists them
  as missing, which is expected.

## Carried over
