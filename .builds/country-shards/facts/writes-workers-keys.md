Read-only survey. Paths are under `/Users/psankar/vetchium/src/backend/` unless noted. Branch `country-shards` already exists, tree clean. The schema has 131 tables; the two count-delta tables have no PK.

## Planning traps
- `internal/idempotency/idempotency.go`: `Run` (L77) begins at L88 and inserts the ledger row (`CreateIdempotency`, L160) before `work` (L172). Token and challenge flows learn the account only inside `work`, so the ledger row's number needs a lookup before `Run`, or a later update.
- `work` receives only `*sqlc.Queries`, not the tx. The number must be set through a query (`set_config`) or a `Request` field.
- No central transaction helper exists. `internal/db/db.go` `Connect` only builds the pool.
- Many batch statements and audit events span several accounts.

## 1. Write paths
Explicit `Begin` calls (no `BeginTx`/`BeginFunc`):

| Where | Count |
|---|---|
| `handlers/hub/*` | 12 (posts 5, profile 2, blocks, follows, messages, users 1 each) |
| `handlers/orgs/*` | 8 (ai 3, settings 2, applications 2, users 1); hub+orgs = 20 |
| `internal/workers` | 20 |
| `internal/federation/commands` | 5 (`sender.go`:185,415,496,583; `executor.go`:98) |
| `internal/federation/events` | 2 (`receiver.go`:135, `deliverer.go`:278) |
| `internal/idempotency`, `internal/handlerauth/credential_lock.go`:35 | 1 each |
| hub `emailchange` / hub, orgs `signupcompletion` | 3 / 1, 1 |
| `cmd/profiling-seed/seed.go`:251 `inTransaction` | 1 |

- Savepoints: `executor.go`:283, `internal/hubreplies/hubreplies.go`:228.
- `globaldirectory` is the global DB.
- Shared wrappers: `handlerauth.RunIdempotent` (`internal/handlerauth/idempotency.go`:66; about 37 operations across admin, hub, orgs) and `handlerauth.WithCredentialLock` (`credential_lock.go`:19; it runs without a tx when `DB == nil`, in unit tests).

**Writes on pool-bound Queries (implicit single-statement tx): about 107 sites, plus 6 passed as function values.** Heuristic scan, so verify with the analyzer below.

| Package | Count | Files / functions |
|---|---|---|
| `handlers/admin` | 12 | `auth/{login,logout,password}.go`, `authorization`, `hubsignupdomains`, `users/{profile,users}.go`, `aiusage.go`:114 |
| `handlers/hub` | 16 | `auth/{login:86,198; logout:17; password:161}`; `messages/messages.go`:395,450; `messages/requests.go`:308,598; `posts/posts.go`:348,450; `users/profile.go`:73,102,131,160,189,218 |
| `handlers/orgs` | 8 | `auth/{login:90,190; logout:16; password:147}`; `contacts/conversations.go`:396; `contacts/profile.go`:111; `settings/company.go`:23; `users/invitations.go`:339 |
| `internal/federation` | 6 | `commands/sender.go`:319,385; `events/deliverer.go`:131,384,419,439 |
| `internal/hub/emailchange` | 3 | `service.go`:225,432,599 (also `reload`, L705) |
| `internal/hub/signupcompletion` | 8 | `service.go`:306-620 |
| `internal/orgs/signupcompletion` | 7 | `service.go`:348-520 |
| `internal/orgs/domainverification` | 9 | `service.go`:198-437 |
| `internal/workers` | 38 + 6 | see section 4; the 6 are `PruneAdmin*` |

`internal/singlecommit/singlecommit.go` is an analyzer that already tells tx-bound from pool-bound writes (it reports only `handlers/`). It could be extended to enforce "every write is in a named tx".

## 2. Principals

| Portal | Middleware | Query (`internal/db/queries/`) |
|---|---|---|
| Hub | `internal/middleware/hub_auth.go`: `HubIdentity` L18, load L34 | `hub_auth.sql`:236 `AuthenticateHubSession` (joins `hub_users`; add `country_shard_id`) |
| Org | `orgs_auth.go`: `OrgIdentity` L21, load L45 | `org_auth.sql`:291 `AuthenticateOrgSession` (joins `orgs`) |
| Admin | `admin_auth.go`: `AdminIdentity` L18 | `admin.sql`:224; no number needed |

The shared wrapper is `portal_auth.go` `Session()`. Mesh requests have no account principal (mTLS), so the number must come from the message.

## 3. Writes with no account
- **Admin:** admin tables get no column, but their audit and idempotency rows use 0. Exceptions about an account, such as `ReadOrgAIUsageTextForAdmin`, use that account's number.
- **Unknown email password reset** (`CreateHubPasswordReset`, `CreateOrgPasswordReset`, `CreateAdminPasswordReset`): token, outbox and audit all derive from the eligible user, so today only the idempotency row is written (ops `hub:request-password-reset`, `orgs:request-password-reset`). There is no unknown-email audit today.
- **Hub signup** (`hub_signup.sql` `CreateHubSignupRequest`): request, outbox and anonymous audits, including rejected, existing-account and registered-elsewhere cases. These need the request's data country, not 0.
- **Org signup** (`CreateOrgSignupRequest`): same pattern. The request has no country yet.
- **Before the account exists:** `Prepare*SignupCompletion`, `CreateProvisioning{HubUser,Org}`, `Abandon*`, `PruneExpired*SignupCompletions` (batch).
- **System:** `drop_expired_partitions` audit, and worker batch audits (section 4).

## 4. Workers (`internal/workers/workers.go`, `org_jobs.go`, `org_ai.go`)

| Job | Queries | Shape |
|---|---|---|
| prune-admin-sessions, prune-admin-ephemeral-data | `PruneExpiredAdminSessions`, `PruneAdmin*`, `PruneConsumedAdmin*` | batch, admin only |
| prune-idempotency | `PruneExpiredIdempotency` | **batch, mixed, including 0** |
| advance-hub-subscriptions | `ClaimDueHubSubscriptions`, `SaveHubSubscriptionStates` | **multi-user batch in one tx** |
| expire-org-openings | `ExpireOrgOpenings` | **batch** |
| expire-org-engagements | `LockDueOrgEngagements`, `ExpireOrgEngagements`, `PruneTerminalEngagementActivityFacts` | **batch** |
| expire-application-offers | `LockDueOrgApplicationOffers`, `ExpireOrgApplicationOffers` | **batch** |
| refresh-hub-applications | `LockOrgApplications*`, `Bump...`, `Mark...Expiring` | **batch** |
| retain-applications | `RetainOrgApplication` | per item |
| retain-org-contacts | `RetainOrgContact`, `RetainOrgConversation`, `DeleteUnusedOrgContact`; `PruneOrgContactCreations` | per item; **prune batch** |
| expire-chat-requests | `ExpirePendingChatRequests`, `LiftChatRequestSenderBlocks`, `Prune{Org,Hub}ChatRequestCreations` | **batch** |
| reap-hub-pending-replies | `ListExpiredPendingHubReplyTexts`, `DeleteHubReplyTextsByIDs` | **batch** |
| reap-hub-pending-follows | `ListExpiredPendingHubFollows`, `hubfollows.ExpirePendingFollow` | per item |
| clean-removed-hub-posts | `GetHubPostForCleanup`, `DeleteHubPost*` | per post page; **may touch other accounts' rows** |
| purge-hub-posts | `RetireHubPosts`, `PurgeHub*` | **batch** |
| fan-out-hub-posts | `ListHubPostsToFanOut`, `ListHubFollowerTenants`, timeline inserts, `DeleteHubPostFanouts` | **many authors and readers** |
| apply-hub-counts | `ApplyHub{Post,User}CountDeltas` | **batch** |
| trim-hub-timelines | `DeleteOldHubTimelineEntries`, `DeleteOldHubFollowLog`, `DeleteHubTimelineEntriesBeyondNewest` | **batch** |
| reap-hub-relationships | `DeleteIdleHubRelationshipCopies`, `ScrubIdleHubRelationships` | **batch** |
| ensure-partitions | `EnsureMonthlyPartitions` | DDL |
| drop-expired-partitions | `DropExpiredPartitions` | audit, no account |
| prune-federation-history | `DeleteExpired/Stale*`, `PruneExpiredFederationOperations` | **batch** |
| deliver-hub-email, deliver-org-email | `Claim*Email` (LIMIT 1), `Mark*`, `Schedule*Retry` | per item |
| queue-hub-application-emails, -message-emails | `Claim*Notice`, `Queue*Email` | per item |
| warn-hub-subscription-expiry | `RecordHubSubscriptionExpiryNotice` | per item |
| reconcile-hub-signup, -org-signup | `signupcompletion.Recover` | per item, **plus batch prune** |
| reconcile-hub-email-change | `emailchange.Recover` | per item |
| drive-federation-commands | `commands.Sender.Recover` | per item |
| deliver-federation-events[-n] | `Claim/Complete/RetryFederationOutboxEvents` | **batch claim and complete**; receive is one tx per event |
| delete-hub-profile-pictures, -org-logos, -offer-letters | `QueueExpired*`, then `Claim/Complete/Retry*Deletion` | **batch queue**, then per item |
| release-hub-aliases, complete-hub-alias-changes | `*FederationOperation*`, `ApplyHubProfileAlias` | per item |
| verify-org-domains | `domainverification.CheckDue`, `ReleaseExpired` | per item |
| prune-org-ephemeral-data | `PruneOrgEphemeralData` | **batch** |
| grant-org-ai-credits, abandon-org-ai-reservations, delete-org-ai-usage-texts | `GrantOrgAICredits`, `AbandonOrgAIReservations`, `DeleteExpiredOrgAIUsageTexts` | **batch** |

Batch audits also go through `InsertHubPostAuditEvent` (apply, clean, purge, trim, reap, prune federation).

## 5. Keys
`credentials.DeriveKey(domain, tenantID, secret)` (`internal/credentials/credentials.go`:32) is called only from `internal/{admin,hub,orgs}/auth/security.go`. Secrets are files named by `{ADMIN,HUB,ORGS}_CREDENTIAL_KEY_FILE` (`internal/appconfig/config.go`:1170-1206).

Binaries: admin-api (admin); hub-api (Hub); orgs-api (orgs); workers (Hub and orgs).

| Subkey | Protects |
|---|---|
| `totp` | `{hub,admin}_users.totp_secret_ciphertext`, `*_totp_enrollments.secret_ciphertext`, `org_user_totp_credentials` (`handlerauth/totp.go`:103,199; `totp_login.go`:76) |
| `outbox` | hub, org, admin `email_outbox.payload_ciphertext` (`orgs/orgmail/payload.go`; worker decrypts in `deliver_hub_email.go`:143) |
| `idempotency` | `idempotency_ledger.response_ciphertext` (`internal/{admin,hub,orgs}/server.go`) |
| `signup-provisioning` | `*_signup_completions.payload_ciphertext` |
| `federation-operation-result` | `federation_operations.response_ciphertext` (`commands/sender.go`:537,608) |
| `email-change-code`, `professional-email-code` | verification code HMACs |
| `picture-`, `logo-`, `offer-letter-object-id` | HMAC-derived object IDs |
| `pagination` | signed cursors, not stored |

- `internal/identitydigest`: shared HMAC of Hub email, `IDENTITY_DIGEST_KEY_FILE`, hub-api and workers. Not tenant-bound.
- `cmd/profiling-seed/tokens.go`: HMAC session tokens.
- Federation inbox and outbox payloads are not encrypted with these keys.

## 6. Direct inserts
- **`/Users/psankar/vetchium/src/db/db-seed/{deu,ind1,sgp,usa1}.sql`:** only `admin_users` and `admin_permissions`, so unaffected.
- **`cmd/dev-seed`:** no direct SQL found.
- **`cmd/profiling-seed`:** `queries/tenant/seed.sql` (generated `internal/tenantdb`), called from `seed.go`/`accounts.go`. Global principals go through `queries/global`.
- **Go integration tests:** no shared helper; each has its own `newFixture`, `newXHarness` or `seedHubUser`. Files with raw inserts:
  - `internal/db/*_integration_test.go` and `audit_trigger_cost_test.go`
  - `internal/workers/*_integration_test.go`
  - `internal/{agencycontacts,agencyconversations,hubapplications,hubapply,hubconsent,hubfollows,hubinterview,huboffer,hubquotes,hubrepeats,hubreplies,hubwithdraw}`
  - `internal/federation/{commands,events}`
  - `internal/hub/{emailchange,signupcompletion}`
  - `handlers/mesh/{commands,posts}_integration_test.go`, `handlers/hub/messages/requests_integration_test.go`
- **Playwright** (`/Users/psankar/vetchium/src/playwright/`):
  - `lib/admin-db.ts` is the shared helper (`sqlScalarForTenant` L170, `openTenantSession` L81; over `psql-sessions*.ts`). Its own inserts are admin only.
  - `ui/{orgs-openings,admin-audit-viewer}.spec.ts`
  - `api/{mesh,opening-tags,org-chat-requests,orgs-openings,admin-audit-viewer,orgs-operations,orgs-subscriptions,orgs-ai,hub-chat-requests,org-contacts,orgs-invitations,orgs-signup,org-job-owners}.spec.ts`

## 7. ON CONFLICT targets equal to the PK (must add `country_shard_id`)
- `InsertHubPostReply`
- `EnsureHubRelationship`, `InsertHubUserBlock`, `EnsureHubRelationshipCopy`, `ApplyHubRelationshipChanged`
- `RouteOrgApplication`, `CreateOrgContact`, `UpsertHubAgencyPointer`, `RecordHubSentChatRequest`
- `UpsertOrgEngagementProjection`, `SaveOrgAISettings` (two tables)
- `InsertHubPostQuote`, `InsertHubPostRepeat`, `InsertHubUserMute`
- `ApplyHubPostCountDeltas`, `ApplyHubUserCountDeltas`
- `ConfirmOrgTOTPEnrollment`, `UpdateOrgPipelineTemplate`, `ReplaceOrgOpeningPipeline`
- `CreateOrgChatRequest`, `SetOrgJobOwner`
- `InsertHubTimelineEntry`, `InsertHubTimelineEntries`, `InsertHubTimelineEntriesForReaders`, `InsertHubTimelineRepeatEntriesForReaders`
- `RecordFederationCommandResult`, `AdvanceFederationEventWatermark`, `AdvanceFederationTenantEventWatermark`
- `SaveOrgOpeningWorkingCopy`, `RequestOrgOpeningChange`, `DecideOrgOpeningRequest`
- `IncrementHubChatRequestCreations`, `RecordHubChatRequestSend`, `SetOrgUserPermissions`

`SetAdminPermissions` also matches, but its table gets no column. Other conflict targets are non-PK uniques or bare `DO NOTHING`, unaffected unless those indexes change.

`INSERT ... SELECT` is pervasive. With explicit column lists, the default should cover it. Note that the default takes one number per tx, so multi-account statements (fan-out, batches, two-local-account commands) need explicit values or splitting.

## 8. Triggers and functions (`/Users/psankar/vetchium/src/db/migrations/00001_init.sql`)
- L554 `enforce_hub_profile_entry_limit`: locks `hub_users` `FOR UPDATE` (L565); six triggers, L590-613.
- L898 `drop_expired_partitions`: inserts into `audit_events` (L945) with no account.
- L807 `ensure_monthly_partitions`: DDL only; partitions use `LIKE ... INCLUDING ALL`.
- L3450 `cancel_upcoming_interviews`, L3574 `end_pending_consents`, L3591 `end_provider_access`: update or delete across an array of applications.
- L4878 `mark_transaction_audited` (sets a tx-local setting) and L4890 `require_audit` (exempts `idempotency_ledger`, `federation_command_ledger`); constraint triggers installed L4921-4950.
- L4377 `touch_hub_relationship` and L2339 `check_opening_tag_oids` write and lock nothing.

`docs/query-locking.md` candidates Q1-Q6 are undecided proposals. Its header says the shard change does not change lock modes, but the inventory needs a recount afterwards. The user asked to implement it too, so plan that decision.
