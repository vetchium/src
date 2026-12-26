# Query locking: inventory and optimization candidates

This document lists which SQL queries take locks, which rows are shared, and
which changes remove waits. Use it to pick query optimizations. The candidates
in section 3 are proposals. The developer has not decided them.

The inventory covers commit `538a40cf`: every query in
`backend/internal/db/queries/` (688, tenant) and
`backend/internal/globaldb/queries/` (34, coordinator). It leaves out the
profiling seeder.

[`shard-design/README.md`](shard-design/README.md) adds `country_shard_id` to
primary keys and foreign keys. It changes no lock mode, so the candidates stay
valid. The inventory needs a new count after that change.

Not verified:

- No load test ran. No wait time in this document is measured.
- No lock test ran, because Docker was not running. The conflicts
  in section 1 come from the PostgreSQL row-lock rules.
- A script classified the queries from their text. The queries in sections 2
  and 3 were also read together with their Go callers.

## 1. Counts

Each query has one class: the strongest lock behavior in its text.

| Class | Queries | Can it wait for another transaction? |
| --- | ---: | --- |
| Read, no lock | 263 | No |
| Insert, no upsert | 53 | On a duplicate key, or on a parent row locked `FOR UPDATE` |
| Upsert (`ON CONFLICT DO UPDATE`) | 26 | On the same key, or on a parent row locked `FOR UPDATE` |
| `UPDATE` or `DELETE`, no locking clause | 205 | On the same row |
| Locking clause that waits | 123 | On the same row |
| `SKIP LOCKED` (workers) | 46 | The claim skips locked rows. Later writes in the statement can wait |
| Advisory lock | 4 | 3 wait on the same key. `TryLockHubCountApplication` never waits |
| Partition maintenance | 2 | Yes, for at most the 1 s `lock_timeout` |
| Total | 722 | |

About 316 queries (reads and inserts) run without a row-lock wait in normal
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

32 queries wait on a row or key that different people use at the same time.
Most other waiting queries touch one user, one login, or one application.

| Shared row | Queries | Who waits |
| --- | ---: | --- |
| `orgs`, one row for each Org | 20 | Org users who create Openings or Contacts, invite users, or change the plan, Listings, pipeline templates, or the logo. Hub users who send the agency a chat request |
| `org_openings`, one row for each Opening | 11 | Every applicant to the Opening, and Org users who edit it |
| AI credit advisory lock, one for each Org | 1 | Org users who reserve, settle, or buy AI credits |

One more wait has a wide reach. `InsertHubTimelineEntriesForReaders` inserts
one post's entries for every local follower in one statement, and each entry
has a foreign key to its reader's `hub_users` row:

- One follower whose `hub_users` row is locked `FOR UPDATE` stops the whole
  statement until that transaction ends.
- The fan-out transaction makes `FOR UPDATE` on each of those followers wait
  until it commits. A sign-in with TOTP takes that lock
  (`LockHubUserCredentialMutation`).

`InsertHubTimelineRepeatEntriesForReaders` behaves the same way.

## 3. Candidates

The order is by expected gain for the effort. Measure before and after each
one (section 5). Do Q2 before Q4, because Q4 can deadlock without it.

| # | Change | Removes | Effort |
| --- | --- | --- | --- |
| Q1 | Hash the password before the row lock | About 50 ms of lock time for each accepted invitation and password reset | Small |
| Q2 | Lock `orgs` with `FOR NO KEY UPDATE` | Inserts that wait on the Org row through a foreign key | Small |
| Q3 | Lock `hub_users` with `FOR NO KEY UPDATE` | The fan-out waits of section 2 | Medium |
| Q4 | Take the Org lock only to create a counted Contact | The Org-wide queue for notes and for Hub users' chat requests | Medium |
| Q5 | Measure hub-apply on one Opening | Nothing yet. It shows whether the application queue needs a change | Small |
| Q6 | Lock `hub_posts` with `FOR NO KEY UPDATE` | Replies that wait while the author edits or removes the post | Small, after one check |

### Q1. Hash the password before the lock

`credentials.HashPassword` runs bcrypt at cost 10. It took 50 ms (mean of 20
runs) on an Apple M3 Pro.

| Where | Lock held during the hash |
| --- | --- |
| [`invitations.go:421`](../backend/handlers/orgs/users/invitations.go), accept an Org invitation | The `orgs` row, from `LockOrgForInvitation`. Every query in the `orgs` row of section 2 waits |
| [`password.go:75`](../backend/internal/handlerauth/password.go), `PasswordReset.Run`, all portals | The user's row, from `LockUser`. For Hub, a fan-out to that user waits |

- In `PasswordReset.Run`, move the hash between `ResolveUser` and `LockUser`.
  `ResolveUser` rejects an unknown token first, so the endpoint still spends no
  CPU on one.
- For the invitation, add a read that checks the token without a lock. Hash
  after that read, then take the lock. `LockOrgForInvitation` checks the token
  again.

### Q2. Use `FOR NO KEY UPDATE` on `orgs`

14 of the 15 queries that lock `orgs` use `FOR UPDATE`. 21 tables have a
foreign key to `orgs`, so an insert into any of them waits.
`SetOrgCompanyDetails` already uses `FOR NO KEY UPDATE`.

Example: hub-apply holds the Opening lock, then `EnsureOrgApplicant` inserts
the person's first `org_applicants` row for that Org. If another transaction
holds the Org lock, that applicant waits, and every applicant behind them on
the same Opening waits too.

The change is safe only if every insert that a lock holder counts takes the
same Org lock. The callers show that it does:

| Counted under the lock | Insert paths, all under the Org lock |
| --- | --- |
| Openings in the quota window | `CreateOrgOpening`, `DuplicateOrgOpening` |
| Seats | `InviteOrgUsers`, `ResendOrgInvitation`, `AcceptOrgInvitation`, `EnableOrgUsers` |
| Pipeline templates | `CreateOrgPipelineTemplate` |
| Listings | `CreateOrgListing` |
| Logo objects | `PrepareOrgLogoUpload` |
| Contacts and chat requests of the day | `CreateOrgContact`, `CreateOrgChatRequest` |

Update the comment on `vetchium.org_seats_in_use` in
`db/migrations/00001_init.sql`, which names `FOR UPDATE`.

### Q3. Use `FOR NO KEY UPDATE` on `hub_users`

35 of the 36 queries that lock `hub_users` use `FOR UPDATE`, and so does the
trigger function `vetchium.enforce_hub_profile_entry_limit`. 28 tables have a
foreign key to `hub_users`.

- Convert the credential, profile, and picture queries, and the trigger
  function. The entry limits stay exact: each counted insert fires the trigger,
  and two holders of `FOR NO KEY UPDATE` still wait for each other.
- A session insert must still wait for a credential change that deletes
  sessions. It does: `CreateHubSession`, `CompleteHubTOTPLogin`, and
  `CompleteHubRecoveryCodeLogin` all update the `hub_users` row. Add a
  concurrency test for this before the change.
- A change to `email_address`, `email_digest`, `handle`, or `profile_alias`
  still takes the stronger lock, because each column has a unique key.

### Q4. Narrow the Org lock on Contacts

`LockOrgForContacts` protects the daily caps, which count rows for the whole
Org. Two callers take it when no cap applies:

| Caller | Today | Change |
| --- | --- | --- |
| [`write.go:77`](../backend/handlers/orgs/contacts/write.go), add a note | Locks the Org for every note, also on an existing Contact | Lock the Contact first. Take the Org lock and read again only when no Contact exists |
| [`requests.go:51`](../backend/internal/agencyconversations/requests.go), a Hub user's chat request | Locks the Org. This path counts toward no cap (MKT-CON-005) | Create the Contact with `ON CONFLICT DO NOTHING`, then lock the Contact. Its refusals (MKT-REQ-003) concern one agency and one Hub user |

- Never take the Org lock while the transaction holds a Contact lock, or two
  requests can deadlock.
- Do Q2 first. A note inserts rows with a foreign key to `orgs` while it holds
  the Contact. With `FOR UPDATE` on the Org, that insert waits for a transaction
  that can be waiting for the same Contact.
- `CreateOrgContact` needs `ON CONFLICT` handling. A chat request that creates
  the Contact without the Org lock can otherwise cause a unique violation there.
- The agency's own chat request
  ([`requests.go:111`](../backend/handlers/orgs/contacts/requests.go)) needs the
  Org lock while its caps are exact. The posting caps are approximate
  (PST-POS-003). The same choice here is a product decision (MKT-DAT-013,
  MKT-REQ-006, MKT-CON-005).

### Q5. Applications to one Opening

`LockOrgOpeningForApplication` holds the Opening row until commit, because the
row holds `next_application_number` (HP-GEN-003). Applications to one Opening
therefore run one at a time. The highest rate for one Opening is 1 divided by
the lock time. Applications to different Openings do not wait for each other.

- Measure the lock time first. Apply Q2 before measuring, because it removes
  the wait on the Org row inside this lock.
- Do not move `EnsureOrgApplicant` before the lock without a new audit event. A
  rejected application would then commit an `org_applicants` row with no audit
  event, and the `audit_required` trigger refuses that commit.
- Keep the live questions read after the lock. It must see a revision that
  committed during the wait.

### Q6. Use `FOR NO KEY UPDATE` on `hub_posts`

`EditHubPost`, `RemoveHubPost`, `RemoveHubRepeat`, and
`GetHubPostQuoteRefForRemoval` lock the post `FOR UPDATE`. Replies, quotes, and
repeats have a foreign key to the post, so their inserts wait.

Check first that the cleanup job finds a reply that commits after the removal.
`ListRemovedHubPostsForCleanup` waits 1 minute after `removed_at`, which covers
a reply already in flight at the removal.

## 4. Leave as they are

| Pattern | Reason |
| --- | --- |
| Post and follower counts | Requests insert delta rows. One worker applies the sums, so no counter row is hot |
| Idempotency, command, and event advisory locks | The key is one request, command, or event. Only its duplicates wait |
| `lockUser` in `hubfollows.go` | One user's follows and blocks wait for each other. The lock fixes the row-lock order |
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

The lock is `FOR UPDATE` unless a mode follows the name.

| Locked table | Count | Queries |
| --- | ---: | --- |
| `hub_users` | 36 | `ApplyHubProfileAlias`, `GetHubAliasMutationState`, `CreateHubLoginChallenge`, `LockHubUserCredentialMutation`, `LockHubEmailCredentialMutation`, `IssueHubEmailChangeChallenge`, `AcceptHubEmailChange`, `SetHubPublicProfile`, `CreateHubWorkExperience`, `UpdateHubWorkExperience`, `DeleteHubWorkExperience`, `CreateHubCertification`, `UpdateHubCertification`, `DeleteHubCertification`, `CreateHubWebsite`, `UpdateHubWebsite`, `DeleteHubWebsite`, `AddHubLanguageAbility`, `DeleteHubLanguageAbility`, `CreateHubEducationalQualification`, `UpdateHubEducationalQualification`, `DeleteHubEducationalQualification`, `CreateHubProfessionalEmail`, `DeleteHubProfessionalEmail`, `SupersedeHubProfessionalEmailChallenges`, `IssueHubProfessionalEmailChallenge`, `PrepareHubProfilePictureUpload`, `LockHubUserForPictureChange`, `GetHubProfilePictureUpload`, `SupersedeHubProfilePictureUploads`, `RetireHubProfilePictureForReplacement`, `ActivateHubProfilePicture`, `RemoveHubProfilePicture`, `LockHubSubscriptionForChange` (no key update), `SaveHubSubscriptionStates`, `RegenerateHubTOTPRecoveryCodes` |
| `orgs` | 15 | `SetOrgCompanyDetails` (no key update), `LockOrgForContacts`, `LockOrgSeatPolicy`, `LockOrgForInvitation`, `LockOrgForListings`, `PrepareOrgLogoUpload`, `LockOrgForLogoChange`, `GetOrgLogoUpload`, `SupersedeOrgLogoUploads`, `RetireOrgLogoForReplacement`, `ActivateOrgLogo`, `RemoveOrgLogo`, `LockOrgOpeningPolicy`, `LockOrgForPipelineTemplates`, `LockOrgForBilling` |
| `hub_posts` | 5 | `EditHubPost`, `RemoveHubPost`, `GetHubPostQuoteRefForRemoval`, `RemoveHubRepeat`, `GetHubPostForCleanup` (no key update) |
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
| `org_users` | 5 | `CreateOrgSession`, `CompleteOrgTOTPLogin`, `DisableOrgUsers`, `EnableOrgUsers`, `SetOrgUserPermissions` |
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
| `hub_posts` | 3 | `SetHubPostAllowReplies`, `SetHubPostCleanupCursor`, `MarkHubPostCleanupDone` |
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
| `org_signup_requests` | 2 | `PruneOrgEphemeralData`, `FailOrgSignupCompletionDomainOwned` |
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
| coordinator `org_domains` | 1 | `DeleteOrgDomain` |

### Other writes and locks

| Class | Count | Queries |
| --- | ---: | --- |
| `SKIP LOCKED` | 46 | `PruneExpiredAdminSessions`, `PruneAdminLoginChallenges`, `PruneAdminTOTPEnrollments`, `PruneAdminPasswordResets`, `PruneAdminInvitations`, `PruneConsumedAdminTOTPRecoveryCodes`, `PruneAdminEmailOutbox`, `PruneExpiredFederationOperations`, `ClaimFederationOutboxEvents`, `ClaimHubApplicationNotice`, `ApplyHubPostCountDeltas`, `ApplyHubUserCountDeltas`, `ClaimHubEmail`, `ScrubIdleHubRelationships`, `DeleteIdleHubRelationshipCopies`, `PurgeHubPostRevisions`, `RetireHubPosts`, `PurgeHubPosts`, `PurgeHubReplyRevisions`, `PurgeHubReplyTexts`, `ClaimHubProfilePictureDeletion`, `ClaimDueHubSubscriptions`, `DeleteOldHubTimelineEntries`, `DeleteOldHubFollowLog`, `ListHubPostsToFanOut`, `PruneExpiredIdempotency`, `AbandonOrgAIReservations`, `DeleteExpiredOrgAIUsageTexts`, `LockOrgApplicationsDueForHubRefresh`, `LockOrgApplicationsWithExpiringOffers`, `LockDueOrgApplicationOffers`, `ExpirePendingChatRequests`, `LiftChatRequestSenderBlocks`, `ClaimHubMessageNotice`, `ClaimOrgEmail`, `LockDueOrgEngagements`, `ClaimOrgLogoDeletion`, `ClaimOrgOfferLetterDeletion`, `ExpireOrgOpenings`, `DeleteExpiredFederationInbox`, `DeleteStaleFederationEventWatermarks`, `DeleteStaleFederationTenantEventWatermarks`, `DeleteExpiredFederationOutbox`, `ReapExpiredHubPrincipalReservations`, `PruneTerminalHubAccountEmailChangeReservations`, `ReapExpiredOrgPrincipalReservations` |
| Insert | 39 | `CreateFederationOperation`, `CreateFederationCommandOperation`, `CreateFederationOutboxEvent`, `CreateFederationOutboxEvents`, `RecordFederationInboxReceipt`, `QueueHubApplicationEmail`, `AuditDroppedHubApplicationNotice`, `InsertHubApplicationNotice`, `InsertHubFollowerDelta`, `InsertHubFollowLog`, `InsertHubPost`, `InsertHubQuotePost`, `InsertHubPostQuoteDelta`, `InsertHubPostRepeatDelta`, `InsertHubPostAuditEvent`, `InsertPendingHubReplyText`, `InsertHubPostReplyDelta`, `CreateIdempotency`, `CreateOrgAIUsageReservation`, `BuyOrgAICreditPack`, `ReadOrgAIUsageTextForAdmin`, `RecordOrgApplicationChanges`, `AssignOrgEngagement`, `CreateOrgContactForHubRequest`, `AuditHubAgencyMessageDeleted`, `InsertHubMessageNotice`, `QueueHubMessageEmail`, `CreateOrgConversationFromRequest`, `PrepareOrgOfferLetterUpload`, `CreateOrgPipelineTemplate`, `RecordProviderApplicationChange`, `ReserveHubPrincipal`, `InsertHubAlias`, `InsertCommandResult`, `InsertGlobalAuditEvent`, `InsertGlobalOutboxEvent`, `InsertAbandonedHubAccountEmailChangeTombstone`, `ReserveOrgPrincipal`, `InsertOrgDomain` |
| Upsert | 26 | `CreateAdminInvitation`, `CreateAdminPasswordReset`, `CreateAdminTOTPEnrollment`, `RecordFederationCommandResult`, `AdvanceFederationEventWatermark`, `AdvanceFederationTenantEventWatermark`, `UpsertHubApplicationProjection`, `InsertHubUserBlock`, `IncrementHubChatRequestCreations`, `EnsureHubRelationshipCopy`, `ApplyHubRelationshipChanged`, `CreateHubPasswordReset`, `CreateHubSignupRequest`, `InsertHubTimelineEntry`, `InsertHubTimelineEntries`, `CreateHubTOTPEnrollment`, `UpsertCorrectedActivityFact`, `EnsureOrgApplicant`, `CreateOrgContact`, `UpsertHubAgencyPointer`, `RecordHubSentChatRequest`, `UpsertOrgEngagementProjection`, `InviteOrgUsers`, `CreateOrgPasswordReset`, `CreateOrgSignupRequest`, `CreateOrgTOTPEnrollment` |
| Insert, `ON CONFLICT DO NOTHING` | 14 | `InsertHubUserMute`, `RecordHubChatRequestSend`, `EnsureHubRelationship`, `InsertHubPostQuote`, `InsertHubRepeatPost`, `InsertHubPostRepeat`, `InsertHubPostReply`, `CreateHubSignupDomain`, `RecordHubSubscriptionExpiryNotice`, `InsertActivityFact`, `GrantOrgAICredits`, `CreateOrgChatRequestOpeningBlock`, `CreateOrgEngagement`, `CreateOrgListing` |
| Advisory lock | 4 | `TryLockHubCountApplication`, `LockIdempotency`, `LockOrgAICredits`, `AcquireCommandLock` |
