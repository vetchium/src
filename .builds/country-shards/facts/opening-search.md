Survey of Opening search for design section 9 / step 6. Paths are relative to /Users/psankar/vetchium/src. Step 6 does not depend on steps 1-5. Nothing fans out, caches or pauses today.

**1. End to end**

| Layer | Location | Notes |
|---|---|---|
| Spec | `typespec/hub/openings/search.tsp` (+ hand-written `.go`, `.ts`) | Ops `/api/hub/search-openings`, `/suggest-opening-orgs` (interface near end). Also mesh relay and peer interfaces |
| Types | same files | `OpeningSearchFilters` (keyword, org_domain, tag_oids, work_countries, work_arrangements, employment_types, posted_within_days, experience_years, education_level, salary_disclosed, pagination_key, limit); `SearchOpeningsRequest` adds sort, `region?`; `OpeningSearchQuery` adds sort, ideal_job_text; `OpeningSearchResult{org, opening}`; response `{openings, next_pagination_key?}`; `SuggestOpeningOrgs{query, region?}` -> `{orgs}` max 10. Go Validate at `search.go:92` |
| Handlers | `backend/handlers/hub/openings/search.go` | `Search`, `SuggestOrgs`, `searchRelayProblem` |
| Reader | `backend/internal/openingsearch/read.go` | `cursor` :62, `parseCursor` :123, `Search` :203, `SuggestOrgs` :274 |
| Client | `backend/internal/publicopeningclient/search.go` | `RelaySearch` :26, `PeerSearch` :43, `validateSearch` :99; `client.go` `peerEndpoint`/`read` (strict `DisallowUnknownFields`, 1 MiB cap :25, new Transport per call) |
| `publicopenings` | `backend/internal/publicopenings/read.go` | Org pages only; search uses just its `LogoSigner` interface (:40) |
| Mesh | `backend/handlers/mesh/opening_search.go`; `internal/routes/mesh_routes.go:84-85,123-124` | `RelaySearchOpenings`, `RelaySuggestOpeningOrgs`, `PeerSearchOpenings`, `PeerSuggestOpeningOrgs`, `searchPeerProblem` |
| Hub routes | `backend/internal/routes/hub_routes.go:181-184` | |
| Wiring | `backend/cmd/hub-api/main.go:95,174`; `cmd/mesh-api/main.go:91,140`; `internal/hub/server.go:60-70` | |

**SQL**, in `backend/internal/db/queries/opening_search.sql` (generated code in `internal/db/sqlc`):
- `SearchOpenings` (:6-99). Order: `rank DESC, matched_tags DESC, first_published_at DESC, domain ASC, opening_number DESC`. Keyset at :84-96.
- `SuggestOpeningOrgs` (:103-126). Order: `lower(display_name), domain`. No cursor.
- Text comparisons lacking `COLLATE "C"`: `hit.domain > cursor_domain` (:93), `ORDER BY hit.domain` (:98), `ORDER BY lower(org.display_name), d.domain` (:125). `org_domain` is a domain over `text` (`db/migrations/00001_init.sql:37`); only post ids use "C".
- Index `org_openings_search_idx` at migration :2425. Search document functions at :2436-2463, column :2504, GIN index :2584.

**Cursor**: base64 RawURL of JSON `{tenant_id, filters, sort, ideal_job_digest, rank, matched_tags, at, domain, number}`. Any mismatch gives `invalid-pagination-key`.

**Sizes and timeouts**:
- Page size 20 by default, 50 maximum; the reader fetches limit+1.
- Relay client timeout is `meshAPIServer.requestTimeout` (5s).
- Peer client timeout is `globalCoordinator.requestTimeout` (5s in `config/ci/ind1.json`).
- `PaginationKey` is at most 4096 chars (`typespec/common/pagination.go:14`). A key holding one position per tenant must store the filters only once.

**2. One region today**
- UI: the `Select` at `hub-ui/src/pages/OpeningSearchPage.tsx:209-222`, over `regionTable.regions` (`hub-ui/src/app/regions.ts`, `regions/{ci,dev,staging,production}.json`). Default is `session.tenantId`; the URL param is `region`.
- API field `region` is omitted when it equals the home tenant (:155).
- Handler: local if nil or own tenant. Otherwise `s.Regions.Region()` checks it, then `s.Openings.RelaySearch(region, query)`, relay, `PeerSearch`, `https://<tenant>.mesh.vetchium.com:8443/api/mesh/opening-search/search`.
- Every failure becomes `hub-region-unavailable`.

**3. Fanout** (`backend/internal/fanout/fanout.go`)
- `Do[K,G,R](ctx, groups map[K]G, read func(ctx, K, G) (R, error), deadline) map[K]Result[R]`, with `Result{Value, Err}`.
- `DefaultDeadline` is 2s. A deadline <=0 means the default.
- Partial failure is just a per-key `Err`. Callers must treat `outcome.Problem` as an error themselves.
- Also `Regroup`, which is not needed here.
- Copy `backend/handlers/mesh/profile.go:359-397` (peer call, then per-tenant unavailable list) or, on the hub-api side, `backend/handlers/hub/posts/embeds.go:153`.
- Tenant list: `regions.Catalog.TenantIDs()` (`backend/internal/regions/catalog.go:139`).

**4. Org suggestions**
- `suggest-opening-orgs`, handler `SuggestOrgs`, query `SuggestOpeningOrgs`.
- UI: `OrgPicker` (`OpeningSearchPage.tsx:547-612`) and `useOpeningOrgSuggestions` (`hub-ui/src/features/openings/queries.ts:72`; 300ms debounce, 2-100 chars).
- The picker is cleared on region change (:213-214).

**5. Best match**
- UI: the sort `Select` (:439-457), disabled without `my-info.ideal_job`, with a link to `/settings/preferences` (:427-434). URL `sort=match`.
- The browser sends only `sort: ideal_job_match`. The handler reads `GetHubIdealJob`, returns `hub-ideal-job-missing` before routing, and sets `query.IdealJobText`, which crosses relay and peer.
- The cursor holds only its SHA-256.
- Home: `hub-ui/src/features/home/IdealJobMatches.tsx` sends `{sort}` with no region and shows the first 3. It is rendered at `EverydayHome.tsx:31`. The keyword box is `OpeningSearchBox.tsx`. A home-tenant-only search for Home needs some way to ask for it, since an omitted region means home today and would mean all tenants under the design.

**6. Logo URLs**
- The answering tenant signs, in `backend/internal/objectstorage/client.go` (`SignLogoGet`, about :170) against its media origin.
- Validity is the constant `readURLTTL = 10 * time.Minute` (:28), shared with pictures and offer letters. There is no config key.
- Signing is once per logo per page (`logoURLs`, `read.go:170`).
- 10 minutes exceeds the 5-minute cache, so a cached URL may have only 5 minutes left.

**7. Caching**
`backend/go.mod` has no LRU or TTL cache dependency (`golang.org/x/sync` is present). I found no in-memory cache package in a grep for lru, ttlcache, ristretto, otter and sync.Map. The cache and the 30s pause are new code.

**8. UI and tests**
- `OpeningSearchPage.tsx`: `OpeningSearch` :107.
  - Paging state :123-130 is a stack of page keys with Previous/Next buttons (:521-538), not load-more.
  - States :460-520; region-unavailable alert :468-475.
  - Card keys are `domain/number` (:513).
- Other files: `features/openings/{queries.ts, searchParams.ts (+ .test.ts), OpeningCard.tsx}`, `api/hub.ts:312-317`.
- `searchParams.ts` `searchStateFromParams` (:89) takes `isRegion`.
- Locales: `hub-ui/src/i18n/locales/{en,de,ta}.ts`, block `openingSearch` (`en.ts:1025-1075`). Affected keys: `description` ("one region at a time"), `region`, `regionUnavailable`.
- `playwright/api/hub-opening-search.spec.ts`, affected tests:
  - :383 ordering and key
  - :567 suggest
  - :639 other region, fail closed
  - :814 validation (includes `region`)
  - :936 mesh routes
  - :1101, :1147, :1204, :1253 ideal job
- `playwright/ui/hub-opening-search.spec.ts`, affected tests:
  - :98 session region
  - :229 hand-edited URL
  - :250 typeahead and region change
  - :311 forward/back paging
  - :366 unavailable region
  - :512 match in another region
- Also `playwright/ui/hub-home.spec.ts` (:111-187), `playwright/lib/hub-api.ts:145`, `deploy/profiling/k6/lib/workloads.ts:137`.
- Unit tests:
  - `openingsearch/read_test.go`
  - `publicopeningclient/search_test.go`
  - `handlers/hub/openings/search_test.go`
  - `handlers/mesh/opening_search_test.go`
  - `typespec/hub/openings/search_test.go`

**9. One-tenant assumptions**
- `PublicOrg` (`typespec/hub/openings/public.tsp:28`) and `PublicOpeningSummary` have no tenant, location, rank or matched_tags. Cards and Home link by domain only (`/org/<domain>/openings/<n>`), and the domain is resolved through the directory (OPN-HUB-007). Opening pages need no change.
- The peer response is the browser's `SearchOpeningsResponse`. The design needs a between-tenant type carrying publication time, matched tags and match rank. `rank` and `matched_tags` are selected in SQL but dropped from results (`read.go:246-255`).
- The response has no field for missing tenants, and no "try again" or ignore-pause request flag.
- The peer returns one `next_pagination_key` at end of page. A merge that consumes only part of a tenant's page must build a position from a result's sort values, and `cursor` is private to `openingsearch`.
- `validateSearch` (`search.go:99`) and strict decoding must be updated with any new field.

**Rules to change** (`agent-guides/openings.md:358-455`): OPN-SRCH-001, 002, 005-010, 013, 014, plus OPN-GEN-001.
- 001 and 002 currently forbid merging, partial answers and cached answers.
- 009 prescribes the region picker.
- PROF-JOB-006 (`agent-guides/hub-profile.md:236`) keeps Home on the home region. PROF-JOB-005 (:232) says the text goes to "that region's peer", which also needs rewording.
