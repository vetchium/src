Paths are under `/Users/psankar/vetchium/src/`; `B/` means `backend/`. Line numbers are from `main`.

## 1. Global directory

Files:
- Wire types: `typespec/directory/{directory.tsp,directory.go,directory.ts}` plus tests. `TenantID`, `IsTenantID` and `tenantPattern` are in `directory.go`.
- Service: `B/internal/globaldirectory/{service,org,hub_email}.go`.
- Handlers: `B/handlers/directory/directory.go`.
- Routes: `B/internal/routes/global_coordinator_routes.go` (`POST /api/global-coordinator/directory/<op>`). Relay twins: `B/handlers/mesh/directory.go`, `B/internal/routes/mesh_routes.go`.
- Queries: `B/internal/globaldb/queries/{directory,org_directory,hub_email_directory}.sql`.
- Schema: `db/global-migrations/00001_init.sql`: `hub_principals.home_tenant_id` :35, `org_principals` :183, transition triggers :154 and :253, `global_audit_events.actor_tenant_id` :407, `global_command_ledger.caller_tenant_id` :422.

| op | tenant field (req / resp) | handler:line | service | query | caller check |
|---|---|---|---|---|---|
| resolve-profile-slug | – / home_tenant_id | :75 | service.go:72 | ResolveProfileSlug | none |
| resolve-principal | – / home_tenant_id | :304 | service.go:625 | ResolveHubPrincipal, ResolveOrgPrincipal | none |
| reserve-hub-principal | yes / yes | :103 | service.go:93 | ReserveHubPrincipal | service.go:99 |
| activate-hub-principal | – / yes | :120 | service.go:166 | ActivateHubPrincipal | service.go:184, sql:153 |
| set-hub-alias | – / yes | :137 | service.go:217 | LockPrincipalForAlias, Delete/InsertHubAlias | service.go:235 |
| resolve-hub-account-email | – / home_tenant_id only | :188 | hub_email.go:139 | ResolveHubAccountEmail | none |
| reserve / finalize / abandon email change | none | :219 / :238 / :257 | hub_email.go:203 / 290 / 340 | *AccountEmailChange* | requireActivePrincipal hub_email.go:414 |
| resolve-org-domain | – / yes | :276 | org.go:59 | ResolveOrgDomain | none |
| reserve-org-principal | yes / yes | :332 | org.go:79 | ReserveOrgPrincipal | org.go:86 |
| activate-org-principal | – / yes | :349 | org.go:134 | ActivateOrgPrincipal | org.go:153, org_directory.sql:52 |
| release / claim-org-domain | – / yes | :366 / :383 | org.go:186 / 219 | Delete/InsertOrgDomain | lockActiveOrg org.go:276 |

- Shared command machinery: `runCommand` (service.go:368). The stored ledger `response_body` also contains `home_tenant_id`.
- Coordinator config (`B/internal/globalcoordinator`): `env`, `database`, `tls`, `identityDigestKeyId`, with unknown fields refused. Files: `config/global-coordinator.json`, `config/ci/…`, `deploy/{staging,profiling}/global-coordinator.json`, `deploy/production/global-coordinator/config.json`.
- Jobs (`B/cmd/global-coordinator/main.go`): `ReapExpiredReservations` every 1 min (Reap{Hub,Org}PrincipalReservations) and `PruneTerminal…EmailChangeReservations` hourly. Both write home_tenant_id as the audit actor.
- The signup country table is `config/signup-regions.json`, `config/ci/signup-regions.json` and `deploy/*/signup-regions.json`, loaded by `B/internal/regions/catalog.go`. Portal tables are `portal-ui/src/regions/*.json`, `hub-ui` and `orgs-ui` `src/app/regions/*.json`.

## 2. directoryclient

`B/internal/directoryclient/client.go`: one method per op (:87–:266), validating `HomeTenantID` at :101, :151, :175, :230, :300, :309. **There is no route cache**: nothing caches a directory answer. Constructed in hub-api, orgs-api and workers (relay) and mesh-api (mTLS).

| method | callers (B/) |
|---|---|
| ResolvePrincipal | federation/commands/executor.go:135; events/receiver.go:208; handlers/mesh/{commands:30, events:104, posts:91,276, blocks:45, conversations:30,77, listings:224, hub_applications:84, provider_work:94,304, agency_profile:142}; handlers/hub/posts/quotes.go:484; internal/orgs/listingread/read.go:147 |
| ResolveProfileSlug | handlers/mesh/{profile:52,139,326, posts:65, blocks:95, agency_profile:74}; handlers/hub/blocks/blocks.go:61 (`Lookup`, reused by posts.go:484 and embeds.go:132) |
| ResolveOrgDomain | handlers/mesh/{openings:234, hub_applications:30}; handlers/hub/posts/quotes.go:153; handlers/hub/applications/commands.go:51; handlers/orgs/auth/signup.go:173; orgs/signupcompletion/service.go:245; orgs/listingread/read.go:110 |
| ResolveHubAccountEmail | handlers/hub/auth/{signup:68, email_change:49}; hub/signupcompletion/service.go:439 |
| mutations | hub and orgs signupcompletion (send `HomeTenantID` at :266 and :338; check it at :657 and :559); hub/emailchange; orgs/domainverification; workers/{complete_hub_alias_changes.go:112, release_hub_aliases.go:87} compare `HomeTenantID` to self |

## 3. Federation kinds

Registries are `B/internal/federation/{commandkinds,eventkinds}/registry.go`. Wire types are `typespec/federation/*.{tsp,go,ts}`.

**Only four payload types hold tenant IDs**, all in `follows.go`:
- `HubFollowSetPayload.follower_tenant_id` (set at hubfollows.go:215). The receiver only validates it and uses `command.SourceTenantID` instead.
- `HubRelationshipChangedPayload.owner_tenant_id` (set :609, read events.go:273).
- `HubTimelinePostAddedPayload.author_tenant_id` (set events.go:56, read :110, :131).
- Its `repeat_of.owner_tenant_id` (set :64, read :127).

The envelope field `DeliverEventRequest.destination_tenant_id` (events.go:259-290) also holds one.

Commands (registration → sender; receiver is the registered func):

| kinds | registered (B/internal) | initiator | sender (B/handlers) |
|---|---|---|---|
| hub-follow-set | hubfollows/hubfollows.go:173 (`handleSet` :318, `settle`) | `Follower` :180 | hub/follows/follows.go:229 |
| hub-post-reply-register | hubreplies/hubreplies.go:42 | `Replier` | hub/posts/replies.go:387 |
| hub-apply / hub-withdraw | hubapply/hubapply.go:34 / hubwithdraw:32 | `hubapplications.Applicant` | hub/applications/{apply.go:92, withdraw.go:50} via commands.go:121 |
| hub-accept-offer, hub-decline-offer | huboffer:33-35 | Applicant | hub/applications/offer.go |
| hub-accept-interview, hub-request-interview-reschedule | hubinterview:42-44 | Applicant | hub/applications/interview.go |
| hub-give/decline-background-check-consent | hubconsent:39-41 | Applicant | hub/applications/consent.go |
| engagement-accept/decline/end/set-reference | engagements/commands.go:25-28 | `Provider` :38 (Org) | orgs/engagements/provider.go:136 |
| work-schedule/change/cancel-interview, record-interview-outcome, submit-interview-feedback, record-assessment, record-background-check-result (all `work-` prefixed) | providerwork/commands.go:36-42 | engagements.Provider | orgs/work/write.go:98 |
| hub-conversation-reply, -message-delete, hub-chat-request, -answer | agencyconversations/commands.go:34-37 | `HubUserInitiator` :42 | hub/messages/{messages.go:256,370; requests.go:273,553} |

Events (B/internal):

| kind | registered | origin | enqueue site |
|---|---|---|---|
| hub-follow-ended | hubfollows/events.go:24 (`applyFollowEnded`) | follower | hubfollows.go:547 |
| hub-relationship-changed | events.go:26 | owner (blocker) | hubfollows.go:599 |
| hub-timeline-post-added (**tenant destination**) | events.go:28 | author | events.go:70; workers/fan_out_hub_posts.go:82-96 |
| hub-reply-edited / -removed | hubreplies/events.go:25,27 | reply author | events.go:230,259 |
| hub-post-removed | hubreplies/events.go:32 | post owner | workers/clean_removed_hub_posts.go:108 |
| hub-post-quoted / -unquoted | hubquotes:30,32 | quoter | hubquotes.go:162,195 |
| hub-post-repeated / -unrepeated | hubrepeats:31,33 | repeater | hubrepeats.go:166,199 |
| hub-application-changed / -removed | hubapplications:345,347 | `OrgOrigin` | hubapplications.go:185,228 |
| engagement-changed | engagements/commands.go:33 | `ConsumerOrigin` project.go:22 | engagements.go:138 |
| agency-pointer-changed, hub-account-deleted, hub-agency-requests-changed, agency-message-deleted | agencycontacts.go:171-177 | pointer / account-deleted / requests-changed origins | agencycontacts.go:152,359,395; messages.go:49 |

Local paths that bypass the relay:
- **Commands:** `Sender.Send` runs a local authority in the creating transaction (sender.go:259-263, `executeInTx`). This writes both accounts' rows in one transaction (follow, reply, apply). It falls to the relay on `ErrMisdirected`. There is no separate local-follow code beyond this. Recovery goes through the relay, and mesh-api executes its own tenant (handlers/mesh/commands.go:47).
- **Events:** local ones use the same outbox, applied in process, one transaction each (deliverer.go:226-315). Quotes and repeats are event-only even locally.
- **Unfollow, block, mute:** one local transaction on the actor's side only, plus an event (hubfollows.go:501, :623, :713).
- **Reads:** local branches at handlers/hub/posts/{posts.go:590,710; replies.go:84,261,898,992,1099; quotes.go:106,323}; hub/applications/commands.go:44 (`GetLocalOrgForDomain`); orgs/listingread/read.go:135,167; agencycontacts.go:227 (source == self).

## 4. Resolution, source checks, storage

| concern | location (B/) |
|---|---|
| Command relay resolve and forward | handlers/mesh/commands.go:21-78; peer handler :80; `commands.FromWire` commands.go:215 |
| Command initiator check | executor.go:116-176 (`resolveInitiator`, `initiatorHomed`); local via `DatabaseLocator` :33 (`IsLocalFederationPrincipal`) |
| Authority check / ledger conflict | executor.go:215-219 / **:202 compares SourceTenantID** |
| Event routing | handlers/mesh/events.go:74-183 (`routeEvents`; tenant destination skips the directory) |
| Event origin check | receiver.go:154-281 |
| Destination / receipt check | receiver.go:316-322 / :303 compares SourceTenantID |
| Watermarks | receiver.go:371-395; federation.sql `AdvanceFederation{,Tenant}EventWatermark`; retention.sql `DeleteStaleFederationTenantEventWatermarks` |
| Digest | events.go:309 includes the destination tenant ID for tenant events; command digest commands.go:182 |
| Peer address | meshwire.go:38,42,53; commands/transport.go:85-97; events/transport.go:68-83; middleware/mesh_identity.go:31-56 |
| Enqueue / claim grouping | events.go:50-68, 201-270; deliverer.go:161, 240, 317 |

`db/migrations/00001_init.sql` columns:
- `federation_command_ledger.source_tenant_id` :686
- `federation_outbox.destination_tenant_id` :710 (CHECK :732)
- `federation_outbox_history` :767
- `federation_inbox.source_tenant_id` :982
- `federation_tenant_event_watermarks.destination_tenant_id` :1020 (in the PK)
- `federation_operations` stores no tenant.

## 5. Stored tenant columns

Schema line, then queries (in `B/internal/db/queries`), then writer and router sites (B/).

| table.column | queries | writes | reads used to route |
|---|---|---|---|
| hub_relationships.remote_tenant_id :4345 (index :4370) | hub_follows: EnsureHubRelationship, SetHubFollower, ApplyHubRelationshipChanged, LockHubRelationship, ScrubIdle…; hub_blocks: Insert/ListHubUserBlock(s); hub_timeline: ListHubFollowerTenants | hubfollows.go:357,377 (SourceTenantID), :632; events.go:170 (""), :273 | **fan-out** workers/fan_out_hub_posts.go:82 (`<> ''` filter) |
| hub_relationship_copies.remote_tenant_id :4397 | hub_follows: EnsureHubRelationshipCopy, Get/Lock…Copy, ListHubFollowing | hubfollows.go:245 | backfill author tenant hubfollows.go:94 |
| hub_timeline_entries.author_tenant_id :4452, repeater_tenant_id :4462 (CHECK :4465) | hub_timeline: InsertHubTimelineEntry, Entries, EntriesForReaders, RepeatEntriesForReaders, ListHubTimelineEntries | hubfollows.go:94; events.go:110,127,131 | handlers/hub/posts/timeline.go:65-80 to `readQuotePosts`, embeds hint :145 |
| hub_user_mutes.muted_tenant_id :4486 | hub_blocks: Insert/ListHubUserMute(s) | hubfollows.go:726 | none found |
| hub_posts.quote_owner_tenant_id :4529 (CHECK :4537-4554) | hub_posts: GetHub(Live)PostsByIDs, ListHubPostsByAuthor; hub_quotes: InsertHubQuotePost; hub_repeats: InsertHubRepeatPost, RemoveHubRepeat; hub_posts_retention: RetireHubPosts; hub_timeline: ListHubPostsToFanOut | handlers/hub/posts/{quotes.go:265, repeats.go:118} | postread.go:280,381 then list_items.go:29,103; fan_out_hub_posts.go:128 |
| hub_post_quotes.quoter_tenant_id :4676 | hub_quotes: Insert/Get/ListHubPostQuote(s) | hubquotes.go:80 (event source) | postread/quotes.go:195 then `groupQuoteRefs` quotes.go:394 |
| hub_post_repeats.repeater_tenant_id :4694 | hub_repeats: InsertHubPostRepeat | hubrepeats.go:84 (event source) | none found |
| hub_reply_texts.post_owner_tenant_id :4718 | hub_replies: InsertPendingHubReplyText, GetHubReplyText, ListHubReplyTextsByAuthor | hubreplies.go:151 (from replies.go:401) | postread/replies.go:307-345 |
| hub_post_replies.author_tenant_id :4789 | hub_replies: Insert/GetHubPostReply(ForUpdate), ListHubPost*Replies, ReplyAuthors, NewestSubReplies | hubreplies.go:351 (command source) | postread/replies.go:288 then replies.go:246-262 (block check local vs remote) |
| hub_signup_completions.conflicting_home_tenant_id :1159 (CHECK :1180) | hub_signup: FailHubSignupCompletionRegisteredElsewhere and completion reads | hub/signupcompletion/service.go:438-480 | :397 to handlers/hub/auth/signup.go:255 (region catalog) |

Other runtime routing by tenant uses directory answers, not stored columns: embeds.go:129-160, quotes.go:470-500 (`Regroup` on not-homed), and mesh reads. Media URLs are signed by the serving tenant, and I found no URL host derived from a stored tenant. `hub_signup.sql CreateHubSignupRequest` also takes `registered_elsewhere_tenant_id`.

## 6. Public contract exposure

| contract | field | portal use |
|---|---|---|
| typespec/problem/hub/signup.{tsp,go,ts} (registered elsewhere) | `tenant_id` | hub-ui CompleteSignupPage.tsx:54-56 links to `/login?region=` |
| typespec/admin/users/profile (my-info) | `tenant_id` | admin-ui HomePage.tsx:40 shows it |
| typespec/orgs/marketplace/{listings, attribution, work/work}.tsp | `unavailable_tenants[]` | orgs-ui FindProvidersPage:364-371 (joins raw IDs), JobsPage:139, CreditedApplicationsPage:57, HomePage:508 |
| typespec/hub/follows/search.tsp:23 | `region` | hub-ui FollowingPage/UserSearch picker (stays per design) |
| typespec/hub/openings/search.tsp:101,138 | `region` | OpeningSearchPage picker (step 6) |
| email links (handlerauth/email_link.go) and ApplicationsPage.tsx:240 | region = tenant | region selection |

Mesh and relay only: `hub/posts/mesh.tsp` `original_owner_tenant_id`, `author_tenant_id`, `quoter_tenant_id` (used by handlers/hub and validated at postsclient/client.go:362,418); `follows/search` relay `tenant`; openings relay `tenant_id`; orgs `marketplace/{,work/}federation.tsp` `tenant`. No ordinary public Hub post or profile response exposes a tenant. The portals' own `session.tenantId`, price tables and login or signup region pickers are client-side.

Pagination cursors in `B/internal/usersearch/usersearch.go:114` embed the region.

## 7. fanout (`B/internal/fanout/fanout.go`)

API: `DefaultDeadline` 2s, `Result[R]`, `Do(ctx, groups, read, deadline)`, `Unresolved`, `Regroup(ctx, dids, resolve, read, deadline)`.

Users: handlers/mesh/{profile.go:323,359; posts.go:273,365; quotes.go:184}; handlers/hub/posts/{quotes.go:456,482; embeds.go:129,153,212}; handlers/hub/follows/search.go:75 (deadline only). `B/internal/orgs/workfanout` is a separate package.

## 8. Mesh tests

- **Go integration:**
  - `B/handlers/mesh/{commands,events}_integration_test.go`: one cross-tenant test each.
  - `posts_integration_test.go`: relay reads, including directory down.
  - `B/internal/federation/commands/{commands,hooks}_integration_test.go`: remote outcomes, recovery, initiator refusal.
  - `events/events_integration_test.go`: about 30 tests (origin refusal, duplicate/conflict, tenant destination, watermarks).
  - `globaldirectory/*_integration_test.go`.
- **Playwright:**
  - `playwright/api/mesh.spec.ts`: directory relay, profile, command and event relay and peer.
  - `global-directory.spec.ts`.
  - Cross-region cases in `hub-{follows,post-replies,post-quotes,blocks,applications}.spec.ts` and `org-{provider-work,engagements}.spec.ts`.
  - Helpers: `playwright/lib/{mesh,coordinator,ci-stack,admin-db,hub-follows}.ts`.
  - UI: `hub-region-*.spec.ts` and `orgs-region-*.spec.ts`. There is no mesh-specific UI spec.
- `make test` runs the whole suite; `make test-go` runs the Go tests.

Also to update in step 4: `B/cmd/profiling-seed` (its own seed SQL and sqlc models carry tenant columns) and `B/cmd/dev-seed`.
