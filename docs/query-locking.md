# Query locking: inventory and optimization candidates

This document lists which SQL queries take locks, which rows are shared, and
which changes remove waits. Use it to pick query optimizations. The candidates
in section 3 are built, except Q5, which is a measurement.

The inventory covers every query in `backend/internal/db/queries/` (817,
tenant) and `backend/internal/globaldb/queries/` (40, coordinator). It leaves
out the profiling seeder. `country_shard_id` is now part of primary keys and
foreign keys ([`shard-design/README.md`](shard-design/README.md)). That changed
no lock mode.

Measured: Q5, and a small load run on one laptop (section 5). Still open:

- No sizing ran on the profiling environment.
- Lock tests cover `orgs`, `hub_users`, and `hub_posts`
  (`backend/internal/db/lock_modes_integration_test.go`). Other conflicts in
  section 1 come from the PostgreSQL row-lock rules.
- A script classified the queries from their text. The queries in sections 2
  and 3 were also read together with their Go callers.

## 1. Counts

Each query has one class: the strongest lock behavior in its text.

| Class | Queries | Can it wait for another transaction? |
| --- | ---: | --- |
| Read, no lock | 365 | No |
| Insert, no upsert | 58 | On a duplicate key, or on a parent row locked `FOR UPDATE` |
| Upsert (`ON CONFLICT DO UPDATE`) | 27 | On the same key, or on a parent row locked `FOR UPDATE` |
| `UPDATE` or `DELETE`, no locking clause | 226 | On the same row |
| Locking clause that waits | 126 | On the same row |
| `SKIP LOCKED` (workers) | 48 | The claim skips locked rows. Later writes in the statement can wait |
| Advisory lock | 5 | 4 wait on the same key. `TryLockHubCountApplication` never waits |
| Partition maintenance | 2 | Yes, for at most the 1 s `lock_timeout` |
| Total | 857 | |

About 420 queries (reads and inserts) run without a row-lock wait in normal
use. An insert often runs in a transaction that already holds a lock, such as
the idempotency lock.

A foreign key makes an insert lock its parent row with `FOR KEY SHARE` until
commit. The parent's lock mode decides whether the insert waits:

| Held on the parent row | Child insert (`FOR KEY SHARE`) | Second holder of the same mode |
| --- | --- | --- |
| `FOR UPDATE`, or `DELETE` | Waits | Waits |
| `FOR NO KEY UPDATE`, or an `UPDATE` of non-key columns | Runs | Waits |
| `FOR SHARE` | Runs | Runs |

The conflict works in both directions: an uncommitted child insert also makes
`FOR UPDATE` on the parent wait.

## 2. Rows that different people share

A parent row that only guards non-key changes or counts is locked `FOR NO KEY
UPDATE`: an insert of a child row runs beside it, and a second holder waits.

| Shared row | Who waits |
| --- | --- |
| `orgs`, one row for each Org | Org users who create Openings, count a new Contact, send a chat request, invite users or accept an invitation, or change the plan, Listings, pipeline templates, or the logo |
| `org_openings`, one row for each Opening | Every applicant to the Opening, and Org users who edit it |
| `org_contacts`, one row for each agency and person | Agency users and the Hub user who write notes, requests, or messages for that pair |
| AI credit advisory lock, one for each Org | Org users who reserve, settle, or buy AI credits |

`FOR UPDATE` remains on these `hub_users` and `hub_posts` rows:

| Query | Why |
| --- | --- |
| `ApplyHubProfileAlias`, `SaveHubSubscriptionStates` | The update changes `profile_alias`, which has a unique key |
| `PurgeHubPosts` | A delete takes that lock |

`InsertHubTimelineEntriesForReaders` and
`InsertHubTimelineRepeatEntriesForReaders` insert one post's entries for every
follower of the author's country shard number in one statement, and each entry
has a foreign key to its
reader's `hub_users` row. Only the three statements above, and an update of
`handle` or an email column, make such a statement wait.

## 3. Candidates

| # | Change | Result |
| --- | --- | --- |
| Q1 | Hash the password before the row lock | Built, for password reset and Org invitations |
| Q2 | Lock `orgs` with `FOR NO KEY UPDATE` | Built |
| Q3 | Lock `hub_users` with `FOR NO KEY UPDATE` | Built |
| Q4 | Take the Org lock only to create a counted Contact | Built |
| Q5 | Measure hub-apply on one Opening | Measured, below. No change |
| Q6 | Lock `hub_posts` with `FOR NO KEY UPDATE` | Built |

### Q1. Hash the password before the lock

`credentials.HashPassword` runs bcrypt at cost 10, about 50 ms on an Apple M3
Pro. `PasswordReset.Run` hashes after it resolves the token and before it locks
the user. Invitation acceptance checks the token without a lock, hashes, and
then locks the Org, which checks the token again. An unknown token costs no
hash.

### Q2. `FOR NO KEY UPDATE` on `orgs`

Every insert that a lock holder counts takes the same Org lock, so a counted
limit stays exact while other inserts run. A new counted limit must keep that
property.

### Q3. `FOR NO KEY UPDATE` on `hub_users`

A sign-in that races a password change still waits: `CreateHubSession`,
`CompleteHubTOTPLogin`, and `CompleteHubRecoveryCodeLogin` update the user's
row. Changing the password now locks the user in a statement of its own first.
Without it, the statement that deletes the sessions could miss a session that
a sign-in committed while it waited.

The Org and Admin password changes (`ChangeOrgPassword`,
`ChangeAdminPassword`) lock the user in the same way.

### Q4. A narrower Org lock on Contacts

A note locks the Contact and takes the Org lock only when the person has none.
A Hub user's chat request takes no Org lock: it creates the Contact with `ON
CONFLICT DO NOTHING` and locks the Contact. The agency's own chat request keeps
the Org lock, so its daily caps stay exact. No transaction takes the Org lock
while it holds a Contact lock.

### Q5. Applications to one Opening

`LockOrgOpeningForApplication` holds the Opening row until commit, because the
row holds `next_application_number` (HP-GEN-003). Applications to one Opening
therefore run one at a time.

`BenchmarkApplyToOneOpening` (`backend/internal/hubapply`) runs 3,000 hub-apply
commands against one Opening. Median applications each second of three runs, on
an Apple M3 Pro (12 cores, 36 GB) with PostgreSQL in Docker:

| Parallel applicants | Before Q1 to Q4 and Q6 | After |
| --- | ---: | ---: |
| 1 | 162 | 159 |
| 8 | 284 | 281 |
| 32 | 212 | 236 |

With 8 applicants the Opening lock is the limit, so one application holds it for
at most 3.5 ms, the time between two commits. The benchmark takes no Org lock
beside the applications, so it does not show what Q2 removes. About 280
applications each second to one Opening is far above the expected load, so the
application number stays on the Opening row.

A later change to the apply path must keep two things:

- `EnsureOrgApplicant` stays after the lock. Moved before it, a rejected
  application would commit an `org_applicants` row with no audit event, and the
  `audit_required` trigger refuses that commit.
- The live questions are read after the lock, so they include a revision that
  committed during the wait.

## 4. Leave as they are

| Pattern | Reason |
| --- | --- |
| Post and follower counts | Requests insert delta rows. One worker applies the sums, so no counter row is hot |
| Idempotency, command, and event advisory locks | The key is one request, command, or event. Only its duplicates wait |
| `lockUser` in `hubfollows.go` | One user's follows and blocks wait for each other. The lock fixes the row-lock order |
| `LockOrgDomain` | The key is one domain. Only its claims and releases wait |
| `LockOrgAICredits` | Reserve and settle use separate transactions, so no lock is held during the model call |
| `SKIP LOCKED` claims | Workers take different rows |
| `FOR SHARE` in the fan-out queries | It orders the insert against an unfollow. Two fan-outs do not block each other |

## 5. How to measure

Run this during a load test to see who waits for whom:

```sql
SELECT waiting.pid, blocker.pid AS blocked_by,
    now() - waiting.state_change AS waiting_for,
    left(waiting.query, 80) AS waiting_query,
    left(blocker.query, 80) AS blocker_query
FROM pg_stat_activity AS waiting
CROSS JOIN LATERAL unnest(pg_blocking_pids(waiting.pid)) AS b(pid)
JOIN pg_stat_activity AS blocker ON blocker.pid = b.pid
ORDER BY waiting_for DESC;
```

With `log_lock_waits` on, PostgreSQL logs each wait longer than
`deadlock_timeout` (1 s by default). Check both with `SHOW`, because no
deployment file sets them.

| Scenario | Shows the effect of |
| --- | --- |
| Many Hub users apply to one Opening while its Org creates Openings | Q2, Q5 |
| Many Hub users send chat requests to one agency | Q4 |
| Users sign in with TOTP while an author with many followers posts | Q3 |
| Users accept invitations to one Org while others apply to it | Q1, Q2 |

The k6 scenario `contention` runs the four together
(`make -C deploy/profiling contention`, after `make profiling`).

### Measured on one laptop, 2026-12-27

Not a sizing. The CI stack of four tenants on one Apple M3 Pro (12 cores, 36 GB;
Docker had 12 CPUs and 17.5 GiB), so no network latency. `sgp` and `deu` each
held 300 Hub users, 10 Orgs, and the content of the three seeding phases, under
two country shard numbers each.

`contention` in `sgp` for 3 minutes, about 7 requests each second. No sample of
`pg_blocking_pids`, taken 793 times, showed a waiting query, and PostgreSQL
counted no deadlock. Times are in milliseconds.

| Request | Each minute | Median | p95 | p99 |
| --- | ---: | ---: | ---: | ---: |
| Apply to the one Opening | 120 | 10.9 | 23.2 | 29.0 |
| Chat request to the one agency | 120 | 12.9 | 30.5 | 36.7 |
| Sign-in: password, then second factor | 30 | 31.4 | 83.4 | 86.8 |
| Post of an author with 100 followers | 6 | 10.8 | 21.0 | 24.9 |
| Sign-in lookup (`find-hub-account`, `find-org`) | 24 | 10.1 | 15.7 | 20.7 |
| Opening search with fixed filters: other tenants' answers from the cache | 60 | 4.6 | 14.3 | 17.7 |
| Opening search with a keyword: every tenant asked, no cache | 60 | 18.6 | 33.4 | 39.8 |

The apply and chat rows include repeats, answered `409`, that end early: each
takes the users in turn and starts again after the last. The sign-in row mixes
two requests, the password and the second factor.

The cache keeps an answer for 5 minutes, so the first search of the run filled
it. All four tenants answered.

Requests between two accounts of one tenant, one client, 40 of each, median
and p95 in milliseconds. Between two numbers, each takes several commits.

| Request | Same number | Two numbers |
| --- | ---: | ---: |
| Follow | 14.5 / 24.0 | 15.5 / 25.0 |
| Reply | 6 / 11.2 | 7 / 9 |
| Apply | 6 / 7.0 | 6 / 8 |

One run of `fan-out-hub-posts` over 100 queued posts, 60 of them by one author,
wrote 3,300 entries for readers of the authors' own numbers. It was measured
with one commit for each number, after 19 ms and 119 ms, and no query was seen
waiting. Each post now commits alone, so readers' rows stay share-locked for
one post only (PST-TL-005).

To test one conflict by hand, hold the first statement in one `psql` session and
run the second in another. The second waits with `FOR UPDATE` and runs with
`FOR NO KEY UPDATE`:

```sql
BEGIN; SELECT 1 FROM vetchium.orgs WHERE org_did = '<org>' FOR UPDATE;
-- second session, any insert with a foreign key to that Org
```

After each change, run `make sqlc`, `make sql-check`, and `make test-go`.
Update section 3 and the inventory below.

## 6. Inventory

A query appears once for each table it locks or writes. Find a query with
`grep -rn 'name: <query>' backend/internal/`.

### Queries with a locking clause that waits

The lock is `FOR UPDATE`, with these exceptions. A query takes `FOR NO KEY
UPDATE` on an `orgs` row, on a `hub_users` row (but not
`ApplyHubProfileAlias` or `SaveHubSubscriptionStates`), on a `hub_posts` row,
on a `hub_articles` row, on a `hub_article_image_objects` row,
and on a `hub_post_replies` row (but not `DeleteHubPostReplyLeaves`). `(share)`
marks `FOR SHARE`.

| Locked table | Count | Queries |
| --- | ---: | --- |
| `hub_users` | 36 | `ApplyHubProfileAlias`, `GetHubAliasMutationState`, `CreateHubLoginChallenge`, `LockHubUserCredentialMutation`, `LockHubEmailCredentialMutation`, `IssueHubEmailChangeChallenge`, `AcceptHubEmailChange`, `SetHubPublicProfile`, `CreateHubWorkExperience`, `UpdateHubWorkExperience`, `DeleteHubWorkExperience`, `CreateHubCertification`, `UpdateHubCertification`, `DeleteHubCertification`, `CreateHubWebsite`, `UpdateHubWebsite`, `DeleteHubWebsite`, `AddHubLanguageAbility`, `DeleteHubLanguageAbility`, `CreateHubEducationalQualification`, `UpdateHubEducationalQualification`, `DeleteHubEducationalQualification`, `CreateHubProfessionalEmail`, `DeleteHubProfessionalEmail`, `SupersedeHubProfessionalEmailChallenges`, `IssueHubProfessionalEmailChallenge`, `PrepareHubProfilePictureUpload`, `LockHubUserForPictureChange`, `GetHubProfilePictureUpload`, `SupersedeHubProfilePictureUploads`, `RetireHubProfilePictureForReplacement`, `ActivateHubProfilePicture`, `RemoveHubProfilePicture`, `LockHubSubscriptionForChange` (no key update), `SaveHubSubscriptionStates`, `RegenerateHubTOTPRecoveryCodes` |
| `orgs` | 15 | `SetOrgCompanyDetails` (no key update), `LockOrgForContacts`, `LockOrgSeatPolicy`, `LockOrgForInvitation`, `LockOrgForListings`, `PrepareOrgLogoUpload`, `LockOrgForLogoChange`, `GetOrgLogoUpload`, `SupersedeOrgLogoUploads`, `RetireOrgLogoForReplacement`, `ActivateOrgLogo`, `RemoveOrgLogo`, `LockOrgOpeningPolicy`, `LockOrgForPipelineTemplates`, `LockOrgForBilling` |
| `hub_posts` | 5 | `EditHubPost`, `RemoveHubPost`, `GetHubPostQuoteRefForRemoval`, `RemoveHubRepeat`, `GetHubPostForCleanup` (no key update) |
| `hub_article_image_objects` | 2 | `GetHubArticleImageUpload`, `LockHubArticleImagesForRefs` (both no key update) |
| `hub_articles` | 1 | `LockHubArticle` (no key update) |
| `org_users` | 5 | `CreateOrgLoginChallenge`, `LockOrgUserCredentialMutation`, `LockOrgUserByEmail`, `LockOrgUserForOfferLetter`, `RegenerateOrgTOTPRecoveryCodes` |
| `admin_users` | 4 | `CreateAdminLoginChallenge`, `LockAdminUserCredentialMutation`, `LockAdminEmailCredentialMutation`, `RegenerateAdminTOTPRecoveryCodes` |
| `hub_post_replies` | 4 | `GetHubPostReplyForUpdate` (no key update), `SetHubPostReplyState` (no key update), `ClearHubPostReplyCopy` (no key update), `DeleteHubPostReplyLeaves` |
| `hub_signup_completions` | 4 | `CreateProvisioningHubUser`, `CompleteProvisioningHubUser`, `AbandonExpiredHubSignupCompletion`, `FailHubSignupCompletionRegisteredElsewhere` |
| `hub_signup_requests` | 4 | `ResolveHubSignupForCompletion`, `PrepareHubSignupCompletion`, `CreateProvisioningHubUser`, `CompleteHubSignup` |
| `hub_professional_emails` | 3 | `SupersedeHubProfessionalEmailChallenges`, `IssueHubProfessionalEmailChallenge`, `VerifyHubProfessionalEmailChallenge` |
| `hub_relationship_copies` | 3 | `LockHubRelationshipCopy`, `InsertHubTimelineEntriesForReaders` (share), `InsertHubTimelineRepeatEntriesForReaders` (share) |
| `org_applications` | 3 | `LockOrgApplicationForWrite`, `LockOrgApplicationForApplicant`, `LockProviderWork` |
| `org_signup_completions` | 3 | `CreateProvisioningOrg`, `CompleteProvisioningOrg`, `AbandonExpiredOrgSignupCompletion` |
| `org_user_invitations` | 3 | `ResendOrgInvitation`, `CancelOrgInvitations`, `AcceptOrgInvitation` |
| `admin_totp_enrollments` | 2 | `GetAdminTOTPEnrollment`, `ConfirmAdminTOTPEnrollment` |
| `hub_account_email_changes` | 2 | `LockHubAccountEmailChange`, `ApplyHubAccountEmailChange` |
| `hub_login_challenges` | 2 | `GetHubLoginChallenge`, `CompleteHubRecoveryCodeLogin` |
| `hub_reply_texts` | 2 | `EditHubReplyText`, `RemoveHubReplyText` |
| `hub_totp_enrollments` | 2 | `GetHubTOTPEnrollment`, `ConfirmHubTOTPEnrollment` |
| `org_contacts` | 2 | `LockOrgContact`, `LockOrgContactByHandle` |
| `org_login_challenges` | 2 | `GetOrgLoginChallenge`, `CompleteOrgRecoveryCodeLogin` |
| `org_openings` | 2 | `LockOrgOpeningForApplication`, `LockOrgOpeningForProviders` |
| `org_totp_enrollments` | 2 | `GetOrgTOTPEnrollment`, `ConfirmOrgTOTPEnrollment` |
| `admin_invitations` | 1 | `CompleteAdminSetup` |
| `admin_login_challenges` | 1 | `GetAdminLoginChallenge` |
| `admin_password_reset_tokens` | 1 | `CompleteAdminPasswordReset` |
| `hub_account_email_change_reservations` | 1 | `LockHubAccountEmailChangeReservation` |
| `hub_certifications` | 1 | `UpdateHubCertification` |
| `hub_educational_qualifications` | 1 | `UpdateHubEducationalQualification` |
| `hub_email_change_challenges` | 1 | `AcceptHubEmailChange` |
| `hub_password_reset_tokens` | 1 | `CompleteHubPasswordReset` |
| `hub_post_quotes` | 1 | `DeleteHubPostQuotesPage` |
| `hub_post_repeats` | 1 | `DeleteHubPostRepeatsForCleanup` |
| `hub_principals` | 1 | `LockPrincipalForAlias` |
| `hub_professional_email_challenges` | 1 | `VerifyHubProfessionalEmailChallenge` |
| `hub_profile_picture_objects` | 1 | `GetHubProfilePictureUpload` |
| `hub_relationships` | 1 | `LockHubRelationship` |
| `hub_websites` | 1 | `UpdateHubWebsite` |
| `hub_work_experiences` | 1 | `UpdateHubWorkExperience` |
| `idempotency_ledger` | 1 | `GetIdempotency` |
| `org_ai_usage` | 1 | `LockOrgAIUsage` |
| `org_conversation_messages` | 1 | `DeleteOrgConversationMessage` |
| `org_logo_objects` | 1 | `GetOrgLogoUpload` |
| `org_offer_letter_objects` | 1 | `GetOrgOfferLetterUpload` |
| `org_password_reset_tokens` | 1 | `CompleteOrgPasswordReset` |
| `org_principals` | 1 | `LockOrgPrincipal` |
| `org_signup_requests` | 1 | `PrepareOrgSignupCompletion` |

### `UPDATE` and `DELETE` without a locking clause

| Written table | Count | Queries |
| --- | ---: | --- |
| `org_applications` | 35 | `BumpOrgApplicationsForHubRefresh`, `MarkOrgApplicationOffersExpiring`, `ExtendOrgApplicationOffer`, `WithdrawOrgApplicationOffer`, `AnswerOrgApplicationOffer`, `ExpireOrgApplicationOffers`, `RecordOrgAssessmentResult`, `RequestOrgBackgroundCheckConsent`, `RecordOrgBackgroundCheckResult`, `RespondOrgBackgroundCheckConsent`, `RetainOrgApplication`, `ShortlistOrgApplication`, `MoveOrgApplicationStage`, `CompleteOrgApplicationStage`, `MarkOrgApplicationNotProgressing`, `RecordOrgApplicationJoined`, `RecordOrgApplicationDidNotJoin`, `RecordOrgApplicationSeparated`, `CorrectOrgApplicationJoinedOn`, `CorrectOrgApplicationSeparatedOn`, `MarkClosedOpeningApplicationsNotProgressing`, `WithdrawOrgApplication`, `SetHubApplicationRefreshTimes`, `EndPerformerWork`, `RouteOrgApplication`, `ClearOrgApplicationRoute`, `ScheduleOrgInterview`, `ChangeOrgInterview`, `CancelOrgInterview`, `RecordOrgInterviewOutcome`, `SubmitOrgInterviewFeedback`, `RespondOrgInterview`, `ScheduleProviderInterview`, `ChangeProviderInterview`, `SubmitProviderInterviewFeedback` |
| `org_contacts` | 12 | `CreateOrgChatRequest`, `SetOrgChatRequestSenderBlock`, `RefreshOrgContactNames`, `RefreshOrgContactNamesFromHubUser`, `AddOrgContactNote`, `EditOrgContactNote`, `DeleteUnusedOrgContact`, `RetainOrgContact`, `SetOrgContactRequestsOff`, `NextOrgContactPointer`, `DeleteOrgContactsWithoutConversationOfPerson`, `AddOrgConversationMessage` |
| `hub_users` | 11 | `CreateHubSession`, `CompleteHubTOTPLogin`, `ChangeHubPassword`, `SetHubPreferredLanguage`, `SetHubResidentCountry`, `SetHubPreferredJobCountries`, `SetHubIdealJob`, `SetHubLookingForJob`, `DismissHubJobSearchPrompt`, `DisableHubTOTP`, `UpdateHubUserAgenciesMayMessage` |
| `admin_users` | 9 | `CreateAdminSession`, `CompleteAdminTOTPLogin`, `ChangeAdminPassword`, `SetAdminPreferredLanguage`, `SetAdminDisplayName`, `CompleteAdminRecoveryCodeLogin`, `DisableAdminTOTP`, `DisableAdminUser`, `EnableAdminUser` |
| `org_domains` | 9 | `RecordOrgDomainPresent`, `RecordOrgDomainAbsent`, `RecordOrgDomainInconclusive`, `RecordReleasedOrgDomainAbsent`, `BeginOrgDomainRelease`, `CompleteOrgDomainRelease`, `BeginOrgDomainReclaim`, `CompleteOrgDomainReclaim`, `RejectOrgDomainReclaim` |
| `org_openings` | 9 | `CreateOrgApplication`, `RequestOrgOpeningChange`, `DecideOrgOpeningRequest`, `WithdrawOrgOpeningRequest`, `SaveOrgOpeningWorkingCopy`, `DiscardOrgOpeningWorkingCopy`, `DiscardOrgOpening`, `SetOrgOpeningTeam`, `ReplaceOrgOpeningPipeline` |
| `org_application_offers` | 8 | `MarkOrgApplicationOffersExpiring`, `WithdrawOrgApplicationOffer`, `AnswerOrgApplicationOffer`, `ExpireOrgApplicationOffers`, `RetainOrgApplication`, `MarkOrgApplicationNotProgressing`, `MarkClosedOpeningApplicationsNotProgressing`, `WithdrawOrgApplication` |
| `org_interviews` | 7 | `RetainOrgApplication`, `EndPerformerWork`, `ChangeOrgInterview`, `CancelOrgInterview`, `RecordOrgInterviewOutcome`, `RespondOrgInterview`, `ChangeProviderInterview` |
| `org_offer_letter_objects` | 7 | `RetainOrgApplication`, `SupersedeOrgOfferLetterUploads`, `MarkOrgOfferLetterUploaded`, `ClaimOrgOfferLetter`, `QueueExpiredOrgOfferLetters`, `RetryOrgOfferLetterDeletion`, `CompleteOrgOfferLetterDeletion` |
| `admin_sessions` | 6 | `ReauthenticateAdminSession`, `DeleteAdminSession`, `DeleteAdminSessionByTokenHash`, `ChangeAdminPassword`, `DisableAdminTOTP`, `DisableAdminUser` |
| `org_sessions` | 6 | `DeleteOrgSessionByTokenHash`, `ReauthenticateOrgSession`, `PruneOrgEphemeralData`, `ChangeOrgPassword`, `DisableOrgTOTP`, `DisableOrgUsers` |
| `admin_login_challenges` | 5 | `CompleteAdminTOTPLogin`, `ChangeAdminPassword`, `CompleteAdminRecoveryCodeLogin`, `DisableAdminTOTP`, `DisableAdminUser` |
| `hub_account_email_changes` | 5 | `MarkHubAccountEmailChangeReserved`, `FailHubAccountEmailChangeDirectly`, `MarkHubAccountEmailChangeCancelling`, `MarkHubAccountEmailChangeSucceeded`, `MarkHubAccountEmailChangeFailed` |
| `org_conversations` | 5 | `SetConversationActivity`, `AddOrgConversationMessage`, `MarkOrgConversationRead`, `MarkOrgConversationsHubUserDeleted`, `RetainOrgConversation` |
| `org_login_challenges` | 5 | `CompleteOrgTOTPLogin`, `PruneOrgEphemeralData`, `ChangeOrgPassword`, `DisableOrgTOTP`, `DisableOrgUsers` |
| `org_users` | 6 | `CreateOrgSession`, `CompleteOrgTOTPLogin`, `DisableOrgUsers`, `EnableOrgUsers`, `SetOrgUserPermissions`, `DismissOrgHomeSetup` |
| `orgs` | 5 | `BeginOrgDomainRelease`, `CompleteOrgDomainReclaim`, `CreateOrgOpening`, `DuplicateOrgOpening`, `SaveOrgSubscription` |
| `federation_operations` | 4 | `RecordFederationOperationRetry`, `ResolveFederationOperation`, `DeleteExpiredFederationCommandOperation`, `AbandonUnsentFederationOperation` |
| `hub_reply_texts` | 4 | `SettleHubReplyTextLive`, `DeletePendingHubReplyText`, `MarkHubRepliesPostRemoved`, `DeleteHubReplyTextsByIDs` |
| `hub_sessions` | 4 | `ReauthenticateHubSession`, `DeleteHubSessionByTokenHash`, `ChangeHubPassword`, `DisableHubTOTP` |
| `hub_signup_completions` | 4 | `RotateHubSignupCompletionHandle`, `MarkHubSignupCompletionReserved`, `RecordHubSignupCompletionRetry`, `PruneExpiredHubSignupCompletions` |
| `org_application_stages` | 4 | `RecordOrgAssessmentResult`, `RecordOrgBackgroundCheckResult`, `MoveOrgApplicationStage`, `CompleteOrgApplicationStage` |
| `org_email_outbox` | 4 | `MarkOrgEmailSent`, `ScheduleOrgEmailRetry`, `MarkOrgEmailFailed`, `PruneOrgEphemeralData` |
| `org_listings` | 4 | `UpdateOrgListing`, `SetOrgListingState`, `DeleteOrgListing`, `SaveOrgSubscription` |
| `org_logo_objects` | 4 | `QueueExpiredOrgLogoUploads`, `RetryOrgLogoDeletion`, `CompleteOrgLogoDeletion`, `SaveOrgSubscription` |
| `org_opening_contents` | 4 | `RequestOrgOpeningChange`, `DecideOrgOpeningRequest`, `DiscardOrgOpeningWorkingCopy`, `DiscardOrgOpening` |
| `org_signup_completions` | 4 | `MarkOrgSignupCompletionReserved`, `FailOrgSignupCompletionDomainOwned`, `RecordOrgSignupCompletionRetry`, `PruneExpiredOrgSignupCompletions` |
| coordinator `hub_account_email_claims` | 4 | `ActivateHubPrincipal`, `ReserveHubAccountEmailChange`, `FinalizeHubAccountEmailChange`, `AbandonReservedHubAccountEmailChange` |
| `federation_outbox` | 3 | `CompleteFederationOutboxEvents`, `RetryFederationOutboxEvents`, `FailFederationOutboxEvent` |
| `hub_agency_pointers` | 3 | `MarkHubAgencyPointerRead`, `SetHubAgencyPointerAnsweredRequest`, `DeleteHubAgencyPointer` |
| `hub_email_outbox` | 3 | `MarkHubEmailSent`, `ScheduleHubEmailRetry`, `MarkHubEmailFailed` |
| `hub_login_challenges` | 3 | `CompleteHubTOTPLogin`, `ChangeHubPassword`, `DisableHubTOTP` |
| `hub_posts` | 7 | `SetHubPostAllowReplies`, `SetHubPostCleanupCursor`, `MarkHubPostCleanupDone`, `SetHubArticlePostLive`, `SetHubArticlePostUnpublished`, `UpdateHubArticlePostForVersion`, `RemoveHubArticlePost` |
| `hub_articles` | 6 | `UpdateHubArticleWorkingCopy`, `InsertHubArticleVersion`, `SetHubArticleSlug`, `PublishHubArticle`, `UnpublishHubArticle`, `DeleteHubArticle` |
| `hub_article_image_objects` | 5 | `ReplaceHubArticleImageRefs`, `ActivateHubArticleImage`, `QueueExpiredHubArticleImageUploads`, `RetryHubArticleImageDeletion`, `CompleteHubArticleImageDeletion` |
| `hub_article_image_refs` | 1 | `ReplaceHubArticleImageRefs` |
| `hub_article_texts` | 1 | `UpdateHubArticleWorkingCopy` |
| `hub_article_versions` | 1 | `PruneHubArticleVersions` |
| `hub_profile_picture_objects` | 3 | `QueueExpiredHubProfilePictureUploads`, `RetryHubProfilePictureDeletion`, `CompleteHubProfilePictureDeletion` |
| `hub_relationship_copies` | 3 | `SetHubRelationshipCopyFollow`, `SettleHubFollow`, `ExpirePendingHubFollow` |
| `hub_relationships` | 3 | `DeleteHubUserBlock`, `SetHubFollower`, `ClearHubFollower` |
| `idempotency_ledger` | 3 | `DeleteExpiredIdempotency`, `CompleteIdempotency`, `DeleteIdempotency` |
| `org_background_checks` | 3 | `RespondOrgBackgroundCheckConsent`, `RetainOrgApplication`, `EndPerformerWork` |
| `org_opening_requests` | 3 | `RequestOrgOpeningChange`, `DecideOrgOpeningRequest`, `WithdrawOrgOpeningRequest` |
| `org_password_reset_tokens` | 3 | `PruneOrgEphemeralData`, `ChangeOrgPassword`, `DisableOrgUsers` |
| `org_totp_enrollments` | 3 | `PruneOrgEphemeralData`, `DisableOrgTOTP`, `DisableOrgUsers` |
| coordinator `hub_account_email_change_reservations` | 3 | `ReserveHubAccountEmailChange`, `FinalizeHubAccountEmailChange`, `AbandonReservedHubAccountEmailChange` |
| `admin_password_reset_tokens` | 2 | `ChangeAdminPassword`, `DisableAdminUser` |
| `admin_totp_enrollments` | 2 | `DisableAdminTOTP`, `DisableAdminUser` |
| `admin_totp_recovery_codes` | 2 | `CompleteAdminRecoveryCodeLogin`, `DisableAdminTOTP` |
| `hub_timeline_entries` | 2 | `DeleteHubTimelineEntriesBeyondNewest`, `DeleteHubTimelineEntriesByAuthor` |
| `org_activity_facts` | 2 | `PruneTerminalEngagementActivityFacts`, `RetainOrgApplication` |
| `org_ai_usage` | 2 | `SettleOrgAIUsage`, `ReleaseOrgAIUsage` |
| `org_application_assessments` | 2 | `RetainOrgApplication`, `SetAssessmentPerformer` |
| `org_background_check_results` | 2 | `RetainOrgApplication`, `SetBackgroundCheckResultPerformer` |
| `org_contact_notes` | 2 | `EditOrgContactNote`, `DeleteOrgContactNotesOfPerson` |
| `org_engagement_assignments` | 2 | `UnassignOrgEngagement`, `DeleteOrgEngagementAssignments` |
| `org_engagements` | 2 | `ChangeOrgEngagement`, `ExpireOrgEngagements` |
| `org_interview_interviewers` | 2 | `RetainOrgApplication`, `ChangeOrgInterview` |
| `org_opening_stages` | 2 | `DiscardOrgOpening`, `ReplaceOrgOpeningPipeline` |
| `org_opening_team_members` | 2 | `DiscardOrgOpening`, `SetOrgOpeningTeam` |
| `org_pipeline_templates` | 2 | `UpdateOrgPipelineTemplate`, `DeleteOrgPipelineTemplate` |
| `org_provider_interview_interviewers` | 2 | `RetainOrgApplication`, `ChangeProviderInterview` |
| `org_signup_requests` | 3 | `PruneOrgEphemeralData`, `FailOrgSignupCompletionDomainOwned`, `SupersedeOrgSignupRequest` |
| `org_user_totp_credentials` | 2 | `CompleteOrgTOTPLogin`, `DisableOrgTOTP` |
| coordinator `hub_principals` | 2 | `ActivateHubPrincipal`, `RecordHubAliasChange` |
| coordinator `org_principals` | 2 | `ActivateOrgPrincipal`, `RecordOrgDomainChange` |
| `admin_permissions` | 1 | `SetAdminPermissions` |
| `hub_application_projections` | 1 | `DeleteHubApplicationProjection` |
| `hub_chat_request_creations` | 1 | `PruneHubChatRequestCreations` |
| `hub_email_change_challenges` | 1 | `SupersedeHubEmailChangeChallenges` |
| `hub_password_reset_tokens` | 1 | `ChangeHubPassword` |
| `hub_post_fanouts` | 1 | `DeleteHubPostFanouts` |
| `hub_post_quotes` | 1 | `DeleteHubPostQuote` |
| `hub_post_repeats` | 1 | `DeleteHubPostRepeat` |
| `hub_post_replies` | 1 | `UpdateHubPostReplyCopy` |
| `hub_signup_domains` | 1 | `UpdateHubSignupDomain` |
| `hub_totp_enrollments` | 1 | `DisableHubTOTP` |
| `hub_totp_recovery_codes` | 1 | `DisableHubTOTP` |
| `hub_user_mutes` | 1 | `DeleteHubUserMute` |
| `org_ai_credit_lots` | 1 | `SettleOrgAIUsage` |
| `org_ai_operation_policies` | 1 | `SaveOrgAISettings` |
| `org_application_routes` | 1 | `ClearOrgApplicationRoute` |
| `org_chat_request_creations` | 1 | `PruneOrgChatRequestCreations` |
| `org_chat_requests` | 1 | `AnswerOrgChatRequest` |
| `org_contact_creations` | 1 | `PruneOrgContactCreations` |
| `org_interview_feedback` | 1 | `RetainOrgApplication` |
| `org_job_owners` | 1 | `SetOrgJobOwner` |
| `org_pipeline_template_stages` | 1 | `UpdateOrgPipelineTemplate` |
| `org_provider_interview_feedback` | 1 | `RetainOrgApplication` |
| `org_totp_recovery_codes` | 1 | `DisableOrgTOTP` |
| `org_user_invitations` | 1 | `PruneOrgEphemeralData` |
| `org_user_passwords` | 1 | `ChangeOrgPassword` |
| `org_user_permissions` | 1 | `SetOrgUserPermissions` |
| coordinator `hub_profile_slugs` | 1 | `DeleteHubAlias` |
| coordinator `org_domains` | 3 | `ActivateOrgPrincipal`, `ClaimOrgDomainRow`, `MarkOrgDomainReleased` |
| `account_country_shards` | 1 | `ForgetAccountCountryShard` |
| `hub_signup_requests` | 1 | `SupersedeHubSignupRequest` |

### Other writes and locks

| Class | Count | Queries |
| --- | ---: | --- |
| `SKIP LOCKED` | 48 | `PruneExpiredAdminSessions`, `PruneAdminLoginChallenges`, `PruneAdminTOTPEnrollments`, `PruneAdminPasswordResets`, `PruneAdminInvitations`, `PruneConsumedAdminTOTPRecoveryCodes`, `PruneAdminEmailOutbox`, `PruneExpiredFederationOperations`, `ClaimFederationOutboxEvents`, `ClaimHubApplicationNotice`, `ApplyHubPostCountDeltas`, `ApplyHubUserCountDeltas`, `ClaimHubEmail`, `ScrubIdleHubRelationships`, `DeleteIdleHubRelationshipCopies`, `PurgeHubPostRevisions`, `RetireHubPosts`, `PurgeHubPosts`, `PurgeHubReplyRevisions`, `PurgeHubReplyTexts`, `ClaimHubProfilePictureDeletion`, `ClaimDueHubSubscriptions`, `DeleteOldHubTimelineEntries`, `DeleteOldHubFollowLog`, `ClaimHubPostFanout`, `PruneExpiredIdempotency`, `AbandonOrgAIReservations`, `DeleteExpiredOrgAIUsageTexts`, `LockOrgApplicationsDueForHubRefresh`, `LockOrgApplicationsWithExpiringOffers`, `LockDueOrgApplicationOffers`, `ExpirePendingChatRequests`, `LiftChatRequestSenderBlocks`, `ClaimHubMessageNotice`, `ClaimOrgEmail`, `LockDueOrgEngagements`, `ClaimOrgLogoDeletion`, `ClaimOrgOfferLetterDeletion`, `ExpireOrgOpenings`, `DeleteExpiredFederationInbox`, `DeleteStaleFederationEventWatermarks`, `DeleteStaleFederationShardEventWatermarks`, `DeleteExpiredFederationOutbox`, `ReapExpiredHubPrincipalReservations`, `PruneTerminalHubAccountEmailChangeReservations`, `ReapExpiredOrgPrincipalReservations`, `QueueUnusedHubArticleImages`, `ClaimHubArticleImageDeletion` |
| Insert | 42 | `CreateFederationOperation`, `CreateFederationCommandOperation`, `CreateFederationOutboxEvent`, `CreateFederationOutboxEvents`, `RecordFederationInboxReceipt`, `QueueHubApplicationEmail`, `AuditDroppedHubApplicationNotice`, `InsertHubApplicationNotice`, `InsertHubFollowerDelta`, `InsertHubFollowLog`, `InsertHubPost`, `InsertHubQuotePost`, `InsertHubPostQuoteDelta`, `InsertHubPostRepeatDelta`, `InsertHubPostAuditEvent`, `InsertPendingHubReplyText`, `InsertHubPostReplyDelta`, `CreateIdempotency`, `CreateOrgAIUsageReservation`, `BuyOrgAICreditPack`, `ReadOrgAIUsageTextForAdmin`, `RecordOrgApplicationChanges`, `AssignOrgEngagement`, `CreateOrgContactForHubRequest`, `AuditHubAgencyMessageDeleted`, `InsertHubMessageNotice`, `QueueHubMessageEmail`, `CreateOrgConversationFromRequest`, `PrepareOrgOfferLetterUpload`, `CreateOrgPipelineTemplate`, `RecordProviderApplicationChange`, `ReserveHubPrincipal`, `InsertHubAlias`, `InsertCommandResult`, `InsertGlobalAuditEvent`, `InsertGlobalOutboxEvent`, `InsertAbandonedHubAccountEmailChangeTombstone`, `ReserveOrgPrincipal`, `AddCountryShards`, `InsertHubArticle`, `InsertHubArticlePost`, `StageHubArticleImage` |
| Upsert | 27 | `CreateAdminInvitation`, `CreateAdminPasswordReset`, `CreateAdminTOTPEnrollment`, `RecordFederationCommandResult`, `AdvanceFederationEventWatermark`, `AdvanceFederationShardEventWatermark`, `UpsertHubApplicationProjection`, `InsertHubUserBlock`, `IncrementHubChatRequestCreations`, `ApplyHubRelationshipChanged`, `CreateHubPasswordReset`, `CreateHubSignupRequest`, `InsertHubTimelineEntry`, `InsertHubTimelineEntries`, `CreateHubTOTPEnrollment`, `UpsertCorrectedActivityFact`, `EnsureOrgApplicant`, `CreateOrgContact`, `UpsertHubAgencyPointer`, `RecordHubSentChatRequest`, `UpsertOrgEngagementProjection`, `InviteOrgUsers`, `CreateOrgPasswordReset`, `CreateOrgSignupRequest`, `CreateOrgTOTPEnrollment`, `RememberAccountCountryShard`, `StoreCountryShards` |
| Insert, `ON CONFLICT DO NOTHING` | 17 | `InsertHubUserMute`, `RecordHubChatRequestSend`, `EnsureHubRelationship`, `InsertHubPostQuote`, `InsertHubRepeatPost`, `InsertHubPostRepeat`, `InsertHubPostReply`, `CreateHubSignupDomain`, `RecordHubSubscriptionExpiryNotice`, `InsertActivityFact`, `GrantOrgAICredits`, `CreateOrgChatRequestOpeningBlock`, `CreateOrgEngagement`, `CreateOrgListing`, `CreateCountryShardKey`, `EnsureHubRelationshipCopy`, `ReplaceHubArticleImageRefs` |
| Advisory lock | 5 | `TryLockHubCountApplication`, `LockIdempotency`, `LockOrgAICredits`, `AcquireCommandLock`, `LockOrgDomain` |
