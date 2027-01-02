# Deferred work

Each item: what is not done, and what must be decided first.

## Code quality

- Go line width: `go.md` asks for 80 columns where practical; nothing enforces
  it. Decide the rule and exemptions for `gofmt`-controlled lines.
- Portal page duplication: `LoginPage`, `TwoFactorPage`, `ReauthenticatePage`,
  `ForgotPasswordPage`, and `ResetPasswordPage` exist in all three portals,
  `ProfilePage` in two. Decide what shared form components own, then collapse
  them. `orgs-ui`'s `isDefiniteRefusal` belongs in `portal-ui` if other portals
  adopt it.
- Log levels: one level per outcome is too coarse (a rejected login and a
  malformed body both log 4xx at info), malformed JSON is logged twice, and no
  setting enables debug. Add a process-wide level first; then decide what the
  level keys off (route, problem type, or status) and where it is configured.
  Keep one record per handler exit.
- `orgs-ui` `PlanOptions`: the `mcp` comparison row falls through to the
  ticket-support entitlement, and a label ternary is a no-op.
  `users.state.disabledManual` is unused in every locale.
- `public_org_openings.sql` hides the Org logo with a hard-coded
  `org_plan_oid <> 'org-free-tier'`, a second authority beside
  `subscriptions.AllowsLogo`. Rely on the downgrade removing the logo, or pass
  the entitlement in from Go.
- A mail server's refusal of a recipient can put the address into the worker
  log: `internal/email/smtp.go` returns the server's text with the error.

## Marketplace

- A tenant does not check the domains in agency pointer and engagement
  payloads against the sending Org.

- Agency notification emails for a new chat request and for an accepted one
  (MKT-REQ-010): the pointer event carries each as a flag, so a later event of
  the pair that overtakes it drops the email. The unread message count no
  longer depends on such a flag. Decide whether the Hub user's tenant derives
  both notices from the request in the pointer.

## Data country

- Migration of a country between two tenants: the procedure for the admins of
  both tenants, and its tools. Section 10 of `docs/shard-design/README.md`
  lists what it needs. The copy test
  (`playwright/degraded/country-copy.spec.ts`) copies a small data set while
  nothing writes.
- The directory holds handles and email hashes of every country. Decide who
  operates it, and in which country.
- Not measured: Opening search between real locations, and the events of one
  post whose followers are in many countries. Measure both on remote hosts.

## Test coverage

- Hub browser paths: signup completion success, TOTP sign-in and management,
  reauthentication success, and the profile fields and failures not yet
  covered.
- Go contract tests for login, password, and TOTP in `typespec/hub/auth`.
- `backend/handlers/mesh` directory relays have no Go tests; only the
  Playwright API suite exercises them.
- Opening tags: no test shows a Simple Icons icon, the `TagOutlined`
  fallback, or `aria-hidden` on either (OPN-TAG-005); none shows that
  applying an AI draft keeps the editor's tags (OPN-TAG-010); and the
  `check_opening_tag_oids` trigger is reached by no test, because the write
  statement refuses an unknown OID first (OPN-TAG-009).
- Flaky Playwright specs under full-suite load. Each passes on a one-worker
  rerun, except `ui/orgs-opening-editor.spec.ts:966`: it failed 1 of 5
  one-worker runs. `leave.click()` timed out after a `history.back()` that
  raised no prompt, which looks like a race in the Orgs leave guard. The other
  specs: `ui/orgs-opening-editor.spec.ts:240`,
  `ui/orgs-typed-pickers.spec.ts:125`,
  `api/orgs-application-transitions.spec.ts:917` (409 version conflict),
  `ui/hub-applications.spec.ts:419`, and `ui/hub-region-links.spec.ts:45`.
  Two `ui/hub-plans.spec.ts` date tests fail when the local timezone has
  passed midnight and UTC has not; they pass with `TZ=UTC`. Find each cause.
- Coverage recorder race: `api-coverage-report` can fail with "missing problem
  type POST /api/orgs/list-openings 403". In `ui/orgs-openings.spec.ts` "a
  suspended organization cannot open Opening pages", the page navigates before
  `observeBrowserResponse` (`playwright/lib/admin-fixtures.ts`) reads the
  body. The report once also saw a `list-engagements` 403 with no problem
  type in that test. Fix the recorder, then check that contract gap.

## Hub

- Payments: plans run on simulated payments everywhere, production included.
  Integrate real processors before charging (see `hub-subscriptions.md`).
  Decide proration, failed-payment grace, billing on a tenant move, plan
  withdrawal, and paid content after a downgrade.
- Account deletion does not exist. It must release the global account-email
  claim.
- Message emails: `queue_hub_message_emails.go` drops the notice of a user who
  is not active without an audit event, so `audit_required` would refuse the
  commit and the queue would stop there. No user can leave `active` today.
  Audit the dropped notice before accounts can be disabled.
- Block and unfollow events: the receiver does not check `OwnerHandle`, and
  unfollow reads by it.
- `validGetMany` (`internal/postsclient`) does not compare the owner handle of
  an answer.
- `hub-timeline-post-added` does not prove the post's author.
- Identity digest key rotation has no procedure, only the key id check.
- Many accounts verifying the same professional address or domain is an abuse
  signal; add admin detection and blocking.
- Profile domain moderation: employer and institution entries accept any valid
  domain. Add an admin policy to block domains and remove existing entries in
  every tenant. Decide exact vs registrable-domain matching, scope,
  propagation, appeals, audit, and whether unblocking restores content.

- Not built for profiles: access to professional-email domain evidence for Orgs
  other than agencies (needs its own authorization, privacy, and contract
  design); Org display metadata or links for profile employer and institution
  domains; picture crops, resizing, responsive variants, and CDN; constructed,
  historical, or script- and region-specific language choices.
- Profile write endpoints still lack malformed-JSON and idempotency-conflict
  replay coverage in the contract report.
- `looking_for_job` is stored but nothing reads it (PROF-JOB-004). Agency
  outreach, matching, or any other use needs its own privacy review first,
  as does sending any Hub-user attribute besides the ideal-job text with a
  search in another tenant (OPN-SRCH-014).
- The Preferences ideal-job editor in hub-ui shows "Unsaved changes" but does
  not block leaving, because it does not call `useUnsavedChangesGuard`.
- Timeline fan-out inserts one Timeline row for each follower, and sends one
  event for each post and `country_shard` (PST-TL-009). Options at scale, each only after
  a profiling run shows the need:
  - for an account above a follower limit, insert no rows and merge its newest
    posts into the page at read time;
  - for a reader who has been away for some days, insert no rows and build the
    Timeline at the next visit;
  - for very large accounts, a gRPC stream or a shared event stream.
- Timeline posts, not built: reactions, mentions, and notifications; Org
  timeline posts; reading old post revisions; replies in the Timeline.
- Author control of a post, decided in `docs/thoughts-behind-vetchium.md` and
  not built: lock a post, limit who can quote it, and detach it from a quote.
  Decide also a setting that lets only people the author follows reply or
  quote.
- Communities: posts with a title and tags, comments, votes, moderators, and
  rank. Decide the tag catalog (the Opening tags or a new one), the most tags
  on a post (proposal: 3), who moderates and in which tenants, the depth of
  comments, and which tenant keeps a vote (proposal: the post owner's). Decide
  the rank formula, and what a reader sees when votes change the order between
  two pages.
- Direct messages between Hub users: reuse the Conversation design. Decide
  whether one tenant keeps both parties' words, as agency conversations do, or
  each party's tenant keeps its own.
- Admin takedown of posts and replies, reports, and appeals: the schema keeps
  `taken_down`. The admins of the author's tenant act. Decide whether the admins
  of other tenants see a hint that a post was taken down or hidden elsewhere.
- Media in posts: decide the plan rules and limits. Decide also whether
  SeaweedFS moves files older than some days to cheaper disks.
- Public post pages: they conflict with PROF-GEN-002, which shows profiles only
  to signed-in users. Decide which data a public page shows.
- Repeats, not built: a list of who repeated a post, Repeat notifications,
  Repeats of Openings, and view-based "seen" for Timeline items.
- Hub user search covers one tenant at a time: the Following page asks the
  user to pick a tenant (PST-SRC-001). Build search across all tenants at
  once. The global directory keeps only handles and aliases, not display
  names, so this needs a global name index or a fan-out to every tenant
  with a merged keyset (as MKT-DIR-002 does). Follow suggestions are also
  deferred.
- Hub user search reads every `hub_users` row of a tenant, because a
  substring match cannot use a btree index (PST-SRC-004). Profile it, then
  add a `pg_trgm` index on display name, handle, and alias if needed.
- Follows: no follow notifications, follow requests, private accounts, or
  following Orgs.
- Follows: the Hub portal shows no notice when polling finds that a pending
  follow ended without the user acting. Causes are expiry, a stale answer, and
  a failure that is not a refusal. Show a notice in each case.
- Account deletion must remove the user's relationship rows and copies,
  follow log entries, and Timeline entries, and the posts and replies of the
  user, in every tenant that holds them. It must also handle what keys on the
  user's DID in every tenant:
  - `federation_event_watermarks` and `federation_inbox` receipts for the
    user's follow, relationship, and post events;
  - `federation_operations` and `federation_outbox` payloads that hold the
    user's handle, such as `hub-follow-set` and
    `hub-relationship-changed`;
  - the scrubbed relationship rows that the reaper keeps for `follower_seq`
    and `version`.
  It must also remove the account's `account_country_shards` row in every
  tenant. A receiver that uses this row does not ask the directory, so it does
  not see that an account is being deleted.
  Delete the watermarks, receipts, and scrubbed rows only after the DID is
  retired, because a late event or command for a live DID needs them.
  Proposal: the directory keeps the account in a `deleting` state while the
  cleanup events go out, and only those events accept it. Decide how long.
- Tags on posts have no tag pages and no Timeline or post filters by tag;
  tags come only from the catalog.
- Articles with co-authors, comments on the text, and approval: decide whose
  tenant keeps the shared text, and who may publish, unpublish, and delete.
  Decide the plan each co-author needs, what a comment anchors to after an edit,
  and what happens when a co-author leaves or blocks another.
- Articles as books that other users can get without DRM: decide the file
  formats, how chapters hold more than one Article's limits, and the licence a
  reader gets. Decide who may get a book, whether it is sold, and whether a
  reader keeps a copy after the author unpublishes or deletes it.
- Article search: decide whether it covers one tenant or all. A search across
  tenants needs a fan-out or a global index, and no tenant keeps a copy of a
  remote text (ART-RD-001). Decide the languages and who can find what.
- Notifications about Articles: decide which events notify (reply, quote,
  Repeat, new Article of a followed user), the channels, and the opt-out. Posts
  have no notifications either, so decide both together.
- Org Articles: decide the permission that writes and publishes, the plan and
  its limits, the public address, and which Org user the audit trail names.
- No quota limits the images of one user: 200 Articles with 25 images of 8 MiB
  allow 40 GB. Decide the quota for each plan, what counts (an image that only
  an old version names is deleted already), and what happens after a downgrade.
- Admin takedown of Articles: decide with the takedown of posts. Decide also
  whether a takedown removes the versions and images, whether the author can
  edit and publish again, and how the author appeals.

## Retention

- `retention.auditEvents` and `retention.federationHistory` are 365 days in
  every tenant. Check whether the law of a tenant's country needs a longer time
  before launch.

## Orgs

- Fault: a second signup request for an email address replaces the
  `org_signup_request_id` of the first (`CreateOrgSignupRequest`), also while a
  completion of the first is in progress. That completion needs the old id, so
  the signup gets stuck. Decide whether a request with a completion in progress
  refuses replacement or keeps its id.
- `ListPendingOrgDomainCommands` orders by `updated_at`, which a failure does
  not change. 25 commands of one `country_shard` that keep failing hold back
  the rest of that number.
- Production DNS verification uses `1.1.1.1:53`. Confirm it, or run a
  validating resolver per tenant, before launch.
- Org check-now is meant to be rate-limited at ingress, but no Traefik rate
  limit exists for it. Only the two account lookups have one.
- Org password, TOTP, and login contracts declare no
  `x-vetchium-security-effects`, unlike their admin and Hub counterparts.
  Decide whether every credential operation must declare them.
- Not built: admin management of blocked signup domains and of Orgs; extra
  domains, primary-domain change, and domain transfer; remembered Org
  sessions; Org migration between tenants.
- The Org terms page (`orgs-ui` `terms.*` strings, every locale) holds
  placeholder text. Replace it and `OrgTermsVersion` before launch; decide
  whether existing Orgs must accept a later version, and how.
- Optional Org profile fields, edited after signup and shown on the Hub:
  description, industry, size band, founding year, and office cities (cities
  only, never street addresses). Prompt from the Orgs home page; never ask at
  signup.
- Legal entity name, registered address, and tax ID: collect only when Org
  payments need them, through the payment provider's checkout, private and
  never shown on the Hub. A home-office address is personal data.
- Org payments: launch is blocked on a real provider integration. The provider
  should own renewals, retries, payment methods, and invoices; Vetchium keeps
  entitlements and a webhook-fed projection, never card data. Decide provider
  (per tenant if needed), proration, when paid entitlements start, tax,
  refunds, billing contacts, and nonpayment consequences.
- Org user management at scale: groups, custom roles beyond the catalog, SCIM
  provisioning (the expected next step for large SSO Orgs), invite links,
  domain auto-join, and an Org-facing audit log viewer.
- Single sign-on for Orgs: a first Google sign-in was built and removed; design
  SSO properly before rebuilding it, covering Google, SAML, and generic
  OAuth/OIDC providers behind one provider-neutral credential model. Decide
  which plans include it and how it relates to the seat cap; whether an Org
  may enforce SSO-only sign-in (so a user suspended at the identity provider
  cannot fall back to a password); lifecycle sync (SCIM or the provider's
  directory API) so disabling a user at the provider disables them here and
  ends their sessions; just-in-time provisioning against invite-only; how the
  provider's second factor relates to Vetchium TOTP; per-Org versus
  per-tenant provider configuration and secrets; the development and CI
  identity provider stand-in; and the login, settings, and callback screens.
- MCP support for Gold Orgs is shown as "Coming soon" in the plan comparison
  and has no contract value until it is built.
- Gold ticket-based support: give Gold Org users a way to raise and track
  support tickets, gated on the plan's ticket-support entitlement
  (`org-subscriptions.md`). Decide between building tickets into the portals
  and integrating a ticketing SaaS, and settle who may open tickets, data
  residency, and response targets.

## Openings

- Not specified: watchers and email
  notifications for requests and decisions (decide recipients, batching, and
  opt-out); cost centers; multi-step or per-Org approval chains; extending
  expiry without a new quota slot.
- Decide entry points to `/org/<domain>`, such as profile employer domains.
- Not built for Opening search: saved searches with alerts (decide storage,
  channel, frequency, and opt-out); keyword search over descriptions (decide
  the index and language handling); prefilling the country filter from
  preferred job countries (it starts empty).
- AI drafting suggesting Opening tags; drafting returns none (OPN-TAG-010).
  Decide the prompt cost of listing the catalog and how suggested OIDs are
  validated.
- Localized Opening tag names: German covers 20 tags and Tamil only
  `artificial-intelligence`. Decide who reviews Tamil and other translations
  before they are seeded.
- Admin visibility of the Opening tag catalog: the Admin portal shows no
  tags. Decide whether Admins only read the catalog or also see its use.
- Orgs Openings list keeps only the tag filter in the URL; state, title,
  hiring manager, recruiter, pending kinds, country, work arrangement, and
  employment type stay in component state, against `ux.md`'s URL-kept
  filters.
- Moderation: Admin takedown of an Opening. Decide whether a takedown is a
  state, the notice to the Org, appeal, audit, and which tenant's admins
  act.
- Pay transparency: some jurisdictions (the EU Pay Transparency Directive,
  several US states) require a salary range. Decide whether `salary` becomes
  required by employing country and who maintains that country list.
- Orgs portal Opening detail heading and breadcrumb show the working-copy
  title before the live title, so a published Opening with an unapproved
  revision is named by its draft. Decide which title names an Opening.
- MCP for Gold Orgs: expose the Opening operations through `mcp-server`
  under the Org user's permissions, as `openings.md` OPN-GEN-005 allows.

## Hiring pipeline and marketplace

Deferred:

- Applicants without a Hub account (credited per MKT-SRC-008, or through an
  Opening invite URL). Decide identity proof, consent
  capture, and the applicant `kind`.
- Unlisted Openings for confidential searches that take candidates only
  through providers or invites. Decide what an invited person may see.
- Résumé files on applications. Decide formats, size, scanning, and the
  cross-tenant upload path (the browser reaches only its home tenant).
- In-product messaging between an employing Org and an applicant (agency
  conversations are specified). Attachments and email notifications to Org
  users for new messages and chat requests.
- Reusable application questions and feedback criteria (a library an Org
  picks from). Decide whether it lives beside pipeline templates and whether
  picking copies ids (HP-QST-002).
- Answer columns are remembered per browser (HP-QST-009). Decide where
  per-user list settings live before saving them on the server.
- Moving a candidacy back a stage and per-candidacy extra stages.
- Offer approval chains; sharing offered compensation with a sourcing
  provider.
- Reference and endorsement stages.
- Provider API credentials and webhooks for assessment and scoring tools
  (MKT-WRK-006).
- Searching Hub profiles, and AI matching of people to assigned Openings
  with outreach. Decide which profiles matching may read and how across
  tenants, and AI credit metering ([`ai.md`](../agent-guides/ai.md)).
- Hub account and Org deletion (neither exists) must delete agency notes at
  once and keep agency conversations and Contacts read-only with the reason
  (MKT-DAT-012, MKT-CNV-011, MKT-CON-004) until retention deletes them.
  Review `marketplace.deletedPartyConversationRetention` (365 days) and the
  730-day Contact retention against erasure law per tenant before launch.
- Sourcing exclusivity per Opening, and a provider brief separate from the
  Opening's internal notes.
- Pushing activity statements into a provider's own accounting tool, where
  the provider issues the invoice.
- Principal migration for marketplace data (MKT-DAT-011) and the deletion
  notices between agency and Hub tenants (MKT-DAT-012).
- Contract staffing and employer of record: timesheets and ongoing billing.
- A Hub user blocking an agency outright, beyond a "Not for N days"
  decline, and reporting its chat requests and messages to Admins. Decide
  the scope and the Admin review. Abuse limits beyond the daily chat request
  caps, including probing which agencies work on an Opening through the
  referral check (MKT-SRC-003).
- Hub chat requests to agencies not assigned to the Opening: decided
  against for now; revisit with abuse data.
- Org terms text for the marketplace posture (MKT-GEN-001, MKT-GEN-002).
- Agency logos in Hub Messages (MKT-HUB-001). The logo lives in the agency's
  tenant. Decide whether the agency tenant signs a URL the pointer carries, its
  lifetime, and refresh when the logo or plan changes.

## AI assistance

Org Opening drafting is built ([`agent-guides/ai.md`](../agent-guides/ai.md)).
Not built:

- Hub AI. Decided: the paid Hub plan gets a monthly grant and may buy packs
  with the Org expiry rules, metered like Orgs in the Hub user's home tenant.
  Decide the grant size, the first Hub operation, and where Hub users see
  their usage and kept text.
- Real payments for credit packs; purchases are simulated. Decide with the
  Org payments integration: refunds, tax, invoices, and unused purchased
  credits.
- Production hosting: no `deploy/production/` tenant has an `ai` block. Decide
  GPU sizing per tenant, model versions (DEU: DeepSeek and Mistral; USA1, SGP,
  IND1: Gemma, whose licence is not open source), data processing agreements,
  and credit prices.
- AI terms: placeholder text in every `orgs-ui` locale. Replace it before
  launch and decide whether Orgs must accept a later version.
- Streaming answers (server-sent events through `http.ResponseController`);
  answers are complete JSON.
- Decision models (typed-answer classifiers such as Laya): a second model kind
  with its own server and per-decision rates, added with the first operation
  that needs typed decisions.
- Frontier third-party models through enterprise endpoints in the tenant's
  country: the catalog allows another host, none is offered.
- Admin reading of kept text needs only `admin:view_ai_usage`; decide whether
  it also needs step-up.
- AI drafting of application questions or feedback criteria; drafting
  returns none (HP-QST-002). Decide the operation and its credit cost.
- Candidate scoring or any operation that evaluates people: settle EU AI Act
  high-risk duties (risk management, logging, human oversight) and NYC Local
  Law 144 bias audits first.

## Global portals

- Not built: anonymous Org pages and Openings, anonymous profile viewing,
  search indexing (needs server-side rendering in the home tenant, never at
  the static host's edge).
- The Vite dev servers cannot call tenant APIs (CORS allows only the
  `*.vetchium.localhost` portal origins). Use `make dev` or Tilt, or decide a
  dev-server origin.
- Signing out skips the unsaved-changes guard: the protected route
  unmounts the page before the blocker runs, so every guarded page discards
  its edits silently (seen in the Opening editor). Decide whether sign-out
  asks first; an expired session must still leave.
- Production TLS issuance and the static-host deploy have not been exercised.
- Release order for Hub signup: `get-signup-details` must be live in every
  tenant's `hub-api` before this `hub-ui` ships, or emailed signup links
  cannot be completed. Neither is deployed; remove this item once both are.
- German and Tamil portal copy has had no native-speaker review, including
  Hub signup and Home, field errors, and the Opening editor's save messages.
  Decide who reviews each language before launch.
- Toasts and confirmation dialogs already open keep their language after a
  language switch. Decide whether that is acceptable or they must translate
  at render like kept errors (`ui.md`).

## Profiling

- Bounded batches: about 20 older claim, purge, and expiry queries take
  their batch as `IN (SELECT ... LIMIT ... FOR UPDATE SKIP LOCKED)`, which
  can take more rows than the limit (`database.md`). Move each to a
  `MATERIALIZED` CTE: find them with a search for `SKIP LOCKED` in
  `backend/internal/db/queries/` and skip the ones that already use one.
- Dataset snapshots: every `make profiling` run seeds from scratch. Decide how
  to save and restore a seeded dataset (a PostgreSQL dump or a volume copy)
  before large datasets make seeding the slowest step.
- TLS in profiling: the APIs answer plain HTTP by IP. Decide whether a run
  needs TLS to measure its cost, and how the hosts get certificates.
- `pprof` endpoints: serve Go profiles on the metrics listener, then decide how
  Grafana or a script collects them during a run.
- Query text: `postgres-exporter` stores query IDs without the query text, so a
  run cannot name its slowest statement. Check the flag of v0.17.1, then turn it
  on.
- Plans at scale: run with `HUB_USERS=100000`. The Org-side full scans
  (`org_opening_stages`, `org_openings`, `org_users`) are the correct plan for
  the small seed. Decide on indexes from that run.
- `audit_required` trigger: it adds about 2 % to a transaction that inserts
  1,000 Timeline rows (`TestAuditTriggerCost`, one laptop). Decide whether
  production keeps it.
- Verification at a cloud provider: every target, `LOAD_HOSTS` included, ran
  on three virtual machines on the control host's private network. Run them
  once on remote hosts behind a provider firewall, with `PROFILING_SSH_OPTS`,
  and fix what differs.

## Demo video

- `make video-demo` fails, though `video-demos-check-ready` passes: `linkToken`
  in `stack.ts` expects `?region=sgp` in emailed links, which now carry the
  country and location, and `record.ts` uses the removed Region picker and
  `?region=sgp` links. Update both, then record again.
- The agency's chat request and suggestion cards read `Opening #1 at
  hogwarts.test`: `OpeningSuggestion` carries only the client domain and
  number. Show the Opening title there, then record the demo again.
- `video-demos/record.ts` waits for a "Welcome back" heading that Hub Home
  no longer shows, so recording fails there. Update it when the demo is next
  recorded.
