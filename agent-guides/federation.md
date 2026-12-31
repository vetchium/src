# Federation

Applies to global identity and routing, the global directory and its claims,
the identity digest key, tenant-to-tenant commands, cross-tenant projections,
`country_shard` migration, and every workflow whose authoritative data lives
outside the caller's tenant. Deployment, certificates, and networks are in
[`mesh-topology.md`](mesh-topology.md); Hub signup and account email changes
are in [`hub-signup.md`](hub-signup.md).

## Trust

- Network reachability is not authentication. Every `mesh-api` has a distinct
  client certificate from the Vetchium private CA, and mesh and global services
  require HTTPS with mutual TLS. Neither a firewall allowlist nor mTLS replaces
  handler authorization.
- Derive the calling tenant from the verified client certificate, never from a
  body, header, source IP, DNS name, or caller-supplied tenant id.
- A tenant mesh-api certificate carries exactly one URI SAN
  `spiffe://mesh.vetchium.com/tenant/<tenant-id>/mesh-api`. Only a chain the
  configured private CA accepts may populate the caller-tenant context.
- A mesh HTTPS listener requires a private-CA client certificate in the
  handshake. The coordinator healthcheck certificate identifies a health
  workload: it may reach `/healthz`, never a tenant identity or directory
  operation.
- A tenant mesh API has two listeners. The relay on `8080` accepts only health
  checks or the mounted bearer credential of its own tenant's API servers and
  workers. The peer listener on `8443` requires a private-CA client
  certificate and applies certificate-derived identity middleware to every
  route. Never register a peer endpoint on the relay mux or expose a relay
  credential to a peer.
- A signed-in browser talks only to its home tenant. Before sign-in it also
  calls the account lookups ([`country-shards.md`](country-shards.md),
  CS-LOG-002). Browser-facing APIs and portals never receive mesh or
  coordinator credentials, and directory endpoints never appear on portal
  ingress. Tenant Hub APIs and
  workers call their local mesh API with the relay credential; only the mesh
  API calls the coordinator, with the tenant's mTLS identity.
- The coordinator and its database are mesh-internal.
  `https://vetchium.com/u/<handle>` is a public navigation entry point, not
  access to the global database.
- The trust model handles crash-stop failures, timeouts, partitions, retries,
  duplicates, and reordering. It does not attempt Byzantine fault tolerance
  between Vetchium-operated tenants.

## Global directory

- One global PostgreSQL database owns principal routing and global uniqueness.
  For a Hub user it stores only the DID, permanent handle, optional paid alias,
  country_shard number, lifecycle state, account-email digest claims, and the
  timestamps those invariants need. For an Org it stores only the DID,
  country_shard number, lifecycle state, and owned domains
  ([`orgs.md`](orgs.md)). The number's tenant is in `country_shards`
  ([`country-shards.md`](country-shards.md)).
- Never store credentials, raw email addresses, profile fields, work-email
  evidence, subscription state, hiring data, or other tenant-owned business
  data there.
- Handles are globally unique, permanent, never reused. A paid alias is a
  separate global claim that may be released and immediately reassigned.
  Handle and alias syntax are disjoint so one `/u/<slug>` lookup is
  unambiguous.
- An account's number and the tenant's copy of the table choose a destination
  (CS-CPY, CS-MSG-001 and CS-MSG-002 in
  [`country-shards.md`](country-shards.md)). A stored number never authorizes
  a caller. A receiver proves the sender by the mTLS certificate and
  CS-MSG-003, in `backend/internal/federation/msgcheck`.
- Local authoritative reads continue during a global outage. CS-CPY-003 lists
  the remote work that continues. Every uniqueness decision fails closed when
  the directory is unavailable.
- Every directory mutation runs inside `runCommand`
  (`backend/internal/globaldirectory`), which writes the command ledger,
  `global_audit_events`, and `global_outbox_events` in the same transaction.
  Only the reaper and prune jobs write outside a command, and they audit in the
  same statement.
- Every command checks that the caller's tenant holds the principal's
  country_shard (`directory-caller-tenant-mismatch`), before the command
  ledger, and requires an active principal, unless its rule says otherwise.
- `resolve-principal` (`{principal_type, principal_did}`, `hub_user` or
  `org`) returns the country_shard number and version of an active principal,
  else `directory-entry-not-found`. It routes durable commands.
- `list-country-shards` (`{}`) returns every country_shard with its data
  country, tenant, and version, to any tenant.

## Identity digest key

- A Hub account email is globally unique through a keyed digest, so the
  coordinator never holds a reversible address. A plain hash would be
  dictionary-reversible.
- **GU-KEY-003** `identitydigest.Key` derives its root as
  `sha256("vetchium-identity-digest-root\x00" + secret)`, with no tenant id. A
  digest is `HMAC-SHA256(root, "vetchium/identity-digest/v1/" + namespace + "\x00" + Normalize(address))`;
  the only namespace is `hub-account-email`. Give any future purpose its own
  namespace so its digests never correlate with account emails.
  The made-up tenant of `find-hub-account` (CS-LOG-003) is another purpose:
  `HMAC-SHA256(root, "vetchium/identity-digest/made-up-hub-tenant/v1\x00" + account digest)`,
  its first 8 bytes modulo the number of tenants in the country table.
- `Normalize` is `lower(btrim(address))` exactly as the database `CHECK`s
  enforce it: trim only ASCII space, no Gmail dot or plus folding. Keep Go
  byte-identical to the database.
- Compute digests only in Go. The key never reaches PostgreSQL.
- **GU-KEY-002** Mount `identity_digest_key` only into each tenant's `hub-api`
  and `workers`, never orgs-api, admin-api, mesh-api, mcp-server, or the
  coordinator. `backend/cmd/global-coordinator` and `backend/cmd/mesh-api`
  must not even transitively import `backend/internal/identitydigest`
  (`backend/internal/architecture`). A package reachable from
  `backend/internal/routes` declares its own `AccountEmailDigester` interface;
  only the `hub-api` and `workers` mains construct the concrete key.
- **GU-CFG-002** `hub-api` passes the key to `hub.Server`, the signup
  completion service, and the email-change service; `workers` passes it to the
  signup and email-change recovery jobs.
- `appconfig.IdentityDigestSecret()` reads `IDENTITY_DIGEST_KEY_FILE`
  (default `/run/secrets/identity_digest_key`) and rejects an empty file.
- The secret is identical in every region — a different key silently breaks
  uniqueness. Production deploy requires the operator-supplied
  `IDENTITY_DIGEST_KEY_FILE` and never generates it per region.
- **GU-KEY-004** `Key.ID()` is the lowercase hex of the first 8 bytes of
  `HMAC-SHA256(root, "vetchium/identity-digest/key-id/v1")`. Every directory
  request carrying a digest also carries `digest_key_id`. The coordinator
  holds only that id (`identityDigestKeyId` in its config) and rejects a
  mismatch with `directory-digest-key-mismatch`.
- No audit payload, outbox payload, mesh payload log, `last_error`, or
  structured log contains an address, digest, or verification code. Global
  audit `entity_id` for claim rows is the Hub user DID, never the digest.
- Verified professional (work) emails are not globally unique; they keep their
  local one-verified-address-per-user-per-domain constraint. An address may be
  one user's account email and anyone's professional email. Duplicate
  verification by unrelated accounts is an abuse-detection concern
  ([`../docs/todo.md`](../docs/todo.md)), not a directory invariant.

## Account email claims

- `hub_account_email_claims` is keyed by the 32-byte digest, with state
  `provisioning`, `active`, or `pending_change`. A user has at most one
  current (`provisioning` or `active`) claim and at most one `pending_change`
  claim; a `pending_change` claim always names its reservation's `change_id`.
- The claim trigger allows only `provisioning → active` (principal already
  active), `pending_change → active` (no other current claim for the user),
  and deletion, and never changes `hub_user_did` or `email_digest`.
- `hub_account_email_change_reservations` is keyed by the tenant's change id
  with state `reserved`, `cancelled`, or `finalized`; only `reserved` may move,
  to either terminal state. A `cancelled` row stays as a tombstone that fences
  a late reserve; only a tombstone from an abandon-before-reserve has a null
  digest.
- Email-change commands write outbox events on the
  `hub_account_email_change_reservation` aggregate (version 1 when written, 2
  after its terminal transition), including stale reservations a reserve
  cancels. Their audit payload is `{schema_version, change_id, state,
  cancelled_change_ids}`, never a digest.

| Problem type | Status | Meaning |
| --- | --- | --- |
| `directory-email-claim-conflict` | 409 | Another claim holds the digest; distinct from `directory-claim-conflict` (handle) |
| `directory-digest-key-mismatch` | 409 | `digest_key_id` differs from the configured id |
| `directory-reservation-expired` | 409 | Reserve arrived after `not_after` by the coordinator's clock; no side effects |
| `directory-reservation-cancelled` | 409 | Reserve for an abandoned change id; no side effects |

- **GU-DIR-001** `resolve-hub-account-email` takes `{email_digest,
  digest_key_id}` and returns only the country_shard number and version for a
  claim in any state, else 404. The `pending_change` claim of an unfinished
  email change counts like the current one. Never return the DID.
- **GU-DIR-011** `org_domains` holds one row for each Org. A release sets
  `released_at`; a domain has at most one unreleased row and one released row.
  `resolve-org-domain` ignores a released row. `resolve-org-sign-in-domain`
  answers with the unreleased active owner, else the released one (CS-LOG-004),
  and serves only sign-in lookups. The activation of another Org on the domain,
  and a claim by another active Org, delete the released row in the same
  statement; a reservation and its expiry leave it. The Org's own reclaim
  clears `released_at`. A claim and a release first take the domain's advisory
  lock (`LockOrgDomain`), after the `org_principals` row lock.
- **GU-DIR-002** `reserve-hub-principal` carries `account_email_digest` and
  `digest_key_id` and inserts a `provisioning` claim in the same statement as
  the principal and handle. Insert the claim before the handle so an email
  conflict returns `directory-email-claim-conflict` and never burns a
  handle-rotation attempt.
- **GU-DIR-003** `activate-hub-principal` activates the principal's
  `provisioning` claim in the same statement.
- **GU-DIR-004** `reserve-hub-account-email-change` (`{command_id, change_id,
  hub_user_did, new_email_digest, not_after, digest_key_id}`), under a lock on
  the reservation row: a reservation owned by another user or the same change
  id with another digest is `directory-state-conflict`; `not_after` passed
  (checked even when the row is missing) is `reservation-expired`; a tombstone
  is `reservation-cancelled`; the same reservation again succeeds unchanged.
  Otherwise, in one statement, cancel the user's other `reserved` reservation
  and delete its claim — the tenant allows one live change per user, so it is
  stale — then insert the reservation and its `pending_change` claim. A digest
  held by anyone, including this user's current claim, is
  `directory-email-claim-conflict` with no reservation row.
- **GU-DIR-005** `finalize-hub-account-email-change` (`{command_id, change_id,
  hub_user_did}`) requires a `reserved` reservation owned by the user, then in
  one statement deletes the user's `active` claim, promotes the
  `pending_change` claim, and marks the reservation `finalized`. Already
  `finalized` succeeds unchanged; `cancelled` or missing is
  `directory-state-conflict`.
- **GU-DIR-006** `abandon-hub-account-email-change` (`{command_id, change_id,
  hub_user_did, not_after}`, deliberately no digest): `reserved` becomes
  `cancelled` and its claim is deleted; a missing reservation gets a
  `cancelled` tombstone with the given `not_after` and a null digest, so
  whichever of a racing reserve and abandon lands first, the address ends up
  unclaimed; `cancelled` succeeds unchanged; `finalized` is
  `directory-state-conflict` (a tenant bug). Audit only when a row changed.
- **GU-DIR-010** The provisioning reaper deletes an expired principal's claim
  in the same statement and records `email_claim_released` in that
  principal's audit event, naming its home tenant as actor. An hourly
  coordinator job prunes terminal reservations once `not_after` is more than
  seven days past, in bounded batches with one summary audit event per home
  tenant. Never reap `pending_change` claims by time; they leave only through
  finalize or abandon.

## Authority

- Every aggregate has exactly one authoritative tenant. Profiles and user-owned
  settings belong to the Hub user's home tenant; applications, candidacies,
  interviews, and offers to the opening owner's tenant.
- A remote principal is represented by its DID and a non-authoritative routing
  hint, never a required shadow account row.
- The authoritative tenant validates business rules, authorization, state, and
  concurrency. Routing evidence and an authenticated calling tenant never
  substitute for business authorization.
- Reads may be proxied synchronously. Writes are commands to the aggregate's
  authority and follow the durable protocol below.

## Durable cross-tenant commands

Use one generic operation ledger at the initiating tenant and one generic
command-result ledger at the authority; no per-feature reliability protocol.

1. Require an idempotency key for every resource-creating request and every
   cross-tenant side effect.
2. Before the first network call, the initiating tenant commits the
   idempotency row and a pending operation holding: a pre-minted
   operation/command id, any pre-minted resource id, the authoritative
   principal DID, the initiating principal type and id (for status
   authorization), a canonical request digest, and the replayable logical
   payload. Never store a bearer secret in the payload. The initiating
   principal need not own the aggregate.
3. Resolve the authoritative number and its tenant, then send the command with
   the same command id and correlation id on every attempt.
4. The authority rejects a reused command id with a different digest and
   replays the stored result for the same digest. When a command names a
   sub-resource by a caller-minted id (a reservation or change id), check that
   the locked row belongs to the principal the caller proved it owns.
5. On first execution, the authority commits the business mutation, audit
   event, replayable result, and outgoing events in one local transaction.
6. A definite success or deterministic `4xx` resolves the initiating
   operation. If the command was sent but its outcome is unknown, return `202
   Accepted` with the operation id. If no command was issued because routing or
   connection setup failed, abandon the operation in the same flow — delete it,
   releasing its idempotency key — and return a retryable `503`: nothing
   happened, and a retry with the same key sends afresh.
7. A recovery worker re-resolves the owner and re-drives the identical command
   until it obtains the stored outcome; only possibly-sent operations (sent, or
   a crash between commit and send) remain to drive. It selects due work by
   `next_attempt_at` and records the attempt, with backoff, before sending, so
   operations stuck on an unreachable authority never hold the front of every
   batch.

- Never hold a database transaction open across a directory or mesh call,
  including inside an idempotency helper's callback: resolve first, then open
  the transaction.
- `backend/internal/federation/commands` implements this protocol for every
  tenant command; features add no ledger, routing, transport, or recovery
  code. Register each kind with its authority `Handler` in
  `backend/internal/federation/commandkinds`, which hub-api, orgs-api,
  mesh-api, and workers all use, and initiate with `Sender.Send` after
  authorizing the caller's own user.
  - `Request.Owner.CountryShardID` is the initiator's number
    ([`country-shards.md`](country-shards.md)): the operation's rows carry it,
    the command carries it as `source_country_shard_id`, and the executor's
    rows carry the authority's.
  - `Request.AggregateID`, kind, and idempotency key identify the operation;
    `RequestDigest` covers the caller's request, not ids minted into the
    payload.
  - A principal is local when this tenant has its row and its copy of the table
    gives it the row's number. A sender runs a command in process only when the
    authority is local and the copy gives it the initiator's number. It never
    loads the table to decide. Every other command goes to the relay. The
    executor checks both numbers of a command of its own tenant too, and loads
    the table before it refuses the initiator. Every process that has an
    executor gives it the table (`ExecutorConfig.Shards`).
  - A local authority with the initiator's number runs in the transaction that
    creates and resolves the operation. For every other authority the sender
    commits the pending operation first and records the outcome after the
    execution, both with the initiator's number: a local authority with another
    number runs in process (CS-MSG-005); else the sender posts to the relay
    `POST /mesh/commands/execute`, which resolves the authority principal to
    `destination_country_shard_id` and its tenant, and executes in mesh-api for
    its own tenant or forwards to that tenant's peer
    `POST /api/mesh/commands/execute`. On `421` the relay loads the table again
    and repeats once; after that the normal retry applies. In-process and relay
    execution share the states, recovery, and abandon rules.
  - A `Handler` gets the transaction, which names the authority's number; its
    writes, audit, and outbox events commit with the command result. It writes
    no row of another account. `Rejected` rolls back its writes and stores the
    problem as the deterministic outcome.
  - Register each kind with an `Initiator`: the acting Hub user, or the acting
    Org user's Org. The handler runs only when it has the source number — for
    an in-process or relay-local command by this tenant's database, for a
    peer's by the CS-MSG-003 checks, before the transaction — else the stored
    outcome is `403 federation-initiator-mismatch`. A check that cannot be made
    is a temporary error and stores nothing. A refusal of a tenant that does
    not hold the source number is answered and not stored, so the holder of the
    number can still run the command. A stored outcome is not replayed
    to a tenant that fails the checks.
  - `Request.Prepare` runs in the transaction that inserts a new pending
    operation, never on a replay. A problem it returns rolls back and answers
    `StateFailed`; no operation remains, so the same key may be sent again.
  - `Registry.RegisterSettle` gives a kind a `SettleFunc`. It runs in the
    transaction that stores a succeeded or failed outcome, in `Send` and
    `Recover`, and in the abandon transaction with `StateUnavailable`. Its error
    rolls that transaction back: `Send` returns it, `Recover` retries later.
  - Outcomes: `StateSucceeded`/`StateFailed` carry the stored status and body;
    `StatePending` is `202` with `PendingOperation`; `StateUnavailable` is a
    retryable `503` after the sender abandoned the never-sent operation.
  - Only the sender's first attempt may abandon, and only while
    `attempt_count` is `0`: every other attempt (recovery, or a replay of a
    pending operation, which drives it again) is recorded first, so a
    not-sent later attempt stays pending and answers `202`.
  - An operation past `expires_at` is no longer recovered, and its key is free
    like any expired idempotency key: the next request with it deletes the
    expired row in the transaction that creates a new operation.
  - The authority refuses an unknown kind (`400`), a destination number that it
    does not hold or that the authority principal does not have
    (`421 federation-authority-misdirected`), and a command id reused with
    another source number, kind, aggregate, or digest
    (`409 federation-command-conflict`). The ledger and the digest hold
    numbers, never a tenant id. The relay adds
    `federation-authority-not-found` (`404`, deterministic),
    `federation-authority-unavailable` (`503`, not sent), and
    `federation-command-outcome-unknown` (`504`).
  - The workers' `drive-federation-commands` job recovers every kind.
- For uncertain Hub browser outcomes, return HTTP `202` with
  `Vetchium.Hub.Operations.PendingOperation`. The user polls
  `/api/hub/operations/status` (`pending`, `succeeded`, `failed`) and replays
  the original request with its original idempotency key for the typed result.
  The status endpoint authorizes operation ownership and returns no payloads or
  secrets. Reuse this shape for remote job applications rather than a
  per-feature polling protocol. Orgs uses the same shape:
  `Vetchium.Orgs.Operations.PendingOperation` and `/api/orgs/operations/status`,
  readable only by the initiating Org user of an active Org.
- Never use PostgreSQL prepared transactions, an HTTP prepare/commit protocol,
  or a cross-database transaction — they couple availability and leave
  prepared work needing operator recovery.

## Transactional outbox and inbox

- An outbox carries effects after an authoritative commit: projections,
  notifications, object deletion, cache invalidation. Enqueuing an event does
  not prove a remote command succeeded and does not replace the command
  ledger.
- Insert the outbox event in the same transaction as the state change. Deliver
  at least once with bounded exponential backoff and alerting on sustained
  failure.
- When the changed entity has no version of its own, version the event by a
  smaller aggregate that does; never skip the event. Coordinator jobs that
  change directory state without a command (reapers, pruning) audit in the same
  statement, naming the affected home tenant as actor.
- The receiver inserts an inbox receipt and applies the effect in one
  transaction. A duplicate event id is a no-op; the same id with a different
  digest is a protocol error.
- A mutable projection carries a durable aggregate version, and the receiver
  keeps a per-aggregate watermark so an older event never overwrites newer
  state.
- `backend/internal/federation/events` implements this for every event kind;
  features add no outbox, routing, transport, or inbox code.
  - Enqueue with `events.Enqueue(ctx, tx, Outgoing{...})` inside the write
    transaction, beside that change's own audit event. An event names a
    destination principal (Hub user or Org), whose number and tenant are
    re-resolved on every attempt, an aggregate type, id, and version, and a
    JSON-object
    payload with no secret. Set `Outgoing.DestinationCountryShardID` instead
    for a number destination: one event for every principal of a
    `country_shard` that the payload concerns (`hub-timeline-post-added`,
    PST-TL-003). Exactly one form is set; the outbox stores type
    `country_shard` with `destination_country_shard_id` and no DID.
  - Register each kind's receiver `Handler` in
    `backend/internal/federation/eventkinds` (mesh-api and workers). It gets
    the receiving transaction and runs only for an event newer than the
    watermark; its writes commit with the inbox receipt, whose
    `federation.event.received` audit event covers them. An error rolls back
    and the event is redelivered.
  - The workers' `deliver-federation-events` jobs claim up to 100 due events
    (`FOR UPDATE SKIP LOCKED`, one lease for the batch), one statement for
    each sender country_shard. Completion, retry, and failure also use one
    transaction for each sender number.
    `workers.deliverFederationEventsConcurrency` (1 to 16, 4 in the shipped
    configs) loops run at once. Each run reads the sender numbers once, the
    longest waiting first, and claims only events due at that time. It repeats
    without a pause; a number that filled a batch goes to the end of the turns,
    and the run ends when no number has more. A local destination is applied in process, each event in a
    transaction of its own that names the destination's number, so one failing
    event never blocks another. The delivered rows then move to the history in
    one transaction for each sender number; a stop between the two redelivers
    the event, and the receipt makes it a no-op. A handler writes the rows of
    the destination's number only, also when another account it concerns is in
    this tenant. The rest go in one relay
    `POST /mesh/events/deliver-batch` (at most 100 events, answering one
    result for each, in order). The relay resolves each distinct destination
    principal once, adds its number to the event, and resolves no number
    destination. A principal's number is its stored entry, else the
    directory's answer (CS-CPY-002). It groups the events by the tenant that
    its `country_shards` table gives the number at this attempt. It applies
    the events its tenant
    holds in process and sends each other tenant's events in one peer `POST
    /api/mesh/events/deliver-batch`, in parallel, at most 8 calls at a time.
    Events that a destination refused as `federation-destination-misdirected`
    are routed again once, after one reload of the table (CS-MSG-002).
    The peer checks every event before it opens a transaction, with one
    `msgcheck.Checker` for the batch, which loads the table at most once and
    looks up each distinct origin principal once. It then applies each event
    in its own transaction, so one bad event never fails the batch.
    The batch calls have their own timeouts, nested inside the 60 s lease:
    `meshAPIServer.eventBatchTimeout` (30s) for the workers' relay call and
    `meshAPIServer.eventPeerTimeout` (20s) for each peer call; the loader
    refuses a peer timeout that is not shorter than the batch timeout, or a
    batch timeout of 60s or more. The deliverer applies local events only
    during the first third of the lease and leaves the rest for a later claim.
    A result holds an outcome or a problem:
    `federation-event-conflict`, `federation-destination-not-found`, and
    `federation-event-origin-mismatch` fail that event, with an error log;
    everything else, including a whole-call failure, retries only the events
    it covers. Retries back off from 2 seconds to 5 minutes; from the tenth
    attempt each failure logs at error.
  - The sender stops retrying an event older than
    `workers.federationEventMaxAge` (`720h`, 30 days): the deliverer marks it
    failed with `event older than the delivery age limit` and audits
    `federation.event.delivery-failed`, without contacting the destination.
    A receiver prunes the receipt of an event, and the watermark of an
    aggregate, `retention.federationHistory` (`8760h`) after they were
    written; a redelivery after that would apply twice or out of order. The
    margin rule: `federationEventMaxAge` must not exceed half of
    `retention.federationHistory`, which the config loader enforces. Other
    tenants' retention cannot be checked locally, so every tenant keeps
    `retention.federationHistory` at least twice the longest
    `federationEventMaxAge` of any tenant.
  - The `prune-federation-history` job deletes receipts
    (`federation_inbox.received_at`), watermarks of both kinds
    (`updated_at`), failed outbox rows (`failed_at`) and pending outbox rows
    whose lease ended (`created_at`) older than `retention.federationHistory`,
    and resolved federation operations past their `expires_at`. The history
    partitions are dropped by `drop-expired-partitions`.
  - Delivery mechanics write no audit event: the claim, the delivery, and a
    retry live in the outbox row's `attempt_count` and `last_error`, in logs,
    and in the `federation_events_total` and `federation_delivery_batch_size`
    metrics. A permanent failure writes `federation.event.delivery-failed`;
    the receiver's `federation.event.received` stays.
  - A delivered row leaves `federation_outbox` for
    `federation_outbox_history` in one statement per batch and sender number,
    so the outbox
    holds only pending and failed rows. The history, partitioned by month
    on `delivered_at`, keeps the event id, kind, destination principal,
    aggregate type, id, and version, attempt count, enqueue and delivery
    times, and the receiver's outcome; it keeps no payload.
  - Every envelope names the sender's number
    (`source_country_shard_id`) and, on the peer leg, one destination number;
    no envelope, inbox, outbox, history, or watermark row holds a tenant id
    (the receipt's audit event names the certificate's tenant as actor).
  - Register a kind for principal destinations with `Registry.Register`, and
    one for number destinations with `Registry.RegisterShardDestination`; an
    event of the other form is refused (`validation-failed` on `kind`). A
    tenant accepts a number destination only when it holds the number, and a
    principal destination only when it holds the number and the account has it
    here (`federation-destination-misdirected` otherwise). A table that cannot
    answer is a temporary failure. In-process delivery applies only a number
    that the tenant's copy gives it and relays every other one, a local row of
    a number that left this tenant included, without loading the table: the
    delivery must not depend on the directory. The handler of a number
    kind reads the principals of the number that it applies to; it gets no
    destination principal.
  - Register each kind with an `Origin`: the principal the event reports on
    (an Org for `hub-application-changed` and `hub-application-removed`). Build
    it with `events.PayloadOrigin` over the payload type that the handler
    decodes with `events.DecodePayload`, which refuses unknown fields: a
    second reading of the payload could name another account than the handler
    acts on. The handler runs only when the origin has the source number and
    the sending tenant holds that number (CS-MSG-003). This tenant's database
    proves an in-process or relay-local origin; `msgcheck` proves a peer's
    from the stored entry, else the directory, before the transaction. A kind
    that reports a deleted account (`hub-account-deleted`) also registers
    `Registry.AllowLocalOriginGone`: its local notice is proven when the
    account has no row and this tenant holds the source number. A number that
    the certificate's tenant does not hold, or an origin of another number,
    records nothing and answers `federation-event-origin-mismatch`, which
    fails the event. When the directory does not answer, nothing is recorded
    and the event is retried.
  - An origin does not prove that the sender owns the row that the event
    changes. A handler whose row can belong to another account compares the
    row's owner before it writes.
  - The watermark key is (kind, destination principal, origin principal,
    aggregate type, id): one change may feed several projections, and no
    sender's version supersedes another's. A number destination keeps its
    watermark in `federation_shard_event_watermarks`, keyed (kind, origin
    principal, aggregate type, id, number): one row for each change and
    number, never one for each destination principal. Kinds that share a
    watermark have the same origin. An event at or below it is
    recorded `superseded` and not applied; a redelivered id is `duplicate`,
    even after its kind is withdrawn; the same id with any other field,
    either number included, or payload digest is `federation-event-conflict`.
    A receipt stores the source number, so the tenant that holds the number
    now may repeat what an earlier holder sent; only that tenant learns of
    the receipt.
  - A kind that ends what another projects (a removal ends a change) joins its
    watermark with `Registry.ShareWatermark` and carries a later version, so a
    delayed change never recreates what the removal deleted.
- A projection is rebuildable and never authoritative. Its absence must not
  turn an acknowledged operation into a false `404`; consult the operation
  ledger or authority while delivery is pending.

## Global claim workflows

Global uniqueness is a directory invariant, so signup, slug, and account-email
changes use reservation/finalization state machines, not outbox-only writes.

- Signup atomically reserves a provisioning DID, permanent handle, account
  email digest, and `country_shard` number. The tenant then creates a
  non-loginable local account. A conditional global transition activates the
  route; only then may the local account become active and mint a session.
- Persist signup completion before contacting the directory: its encrypted
  provisioning payload, request digest, account email digest, DID, handle, and
  stable reserve and activate command ids live in the tenant operation row.
  Once that row exists, any transient directory or local-finalization failure
  returns `202` with the same operation id, including a connection failure
  known to precede transmission. A recovery worker and an exact client replay
  may both advance it. Check deterministic admission failures before preparing
  the operation.
- Every step is idempotent under one operation id; reconcilers finish
  interrupted operations. Reap expired provisioning reservations only after
  their lifetime exceeds the signup completion window. An orphaned local
  provisioning row can never authenticate and is removed after authoritative
  global absence.
- An account email change is a reserve/apply/finalize saga: reserve the new
  digest globally before anything local changes, update `hub_users` only after
  the reservation is confirmed, and finalize (freeing the old digest) only
  after that — never leave an address claimed by nobody or by two users.
  Tenant rules are in [`hub-signup.md`](hub-signup.md).
- Alias claim, change, and release are idempotent global commands. The home
  tenant enforces the required plan.
  - A downgrade removes local alias entitlement immediately and durably
    schedules release. Delivery delay may hold the slug but never makes it
    resolve to the downgraded user. The downgrade release carries the alias it
    saw, bypasses the seven-day user cooldown without changing its timestamp,
    and is a no-op if a newer alias replaced it. User-initiated claim, change,
    and release observe the cooldown.
  - Increment the global alias revision on every actual slug mutation,
    including forced release, so directory versions and outbox order stay
    monotonic.
  - Authenticated profile reads compare an alias route with the home tenant's
    effective alias; a stale directory alias returns not-found.
  - For a user-initiated change, enqueue the replayable operation and
    idempotent `202` response in one tenant transaction before any global
    call. Serialize enqueues per Hub user and record a durable dispatch attempt
    before sending the stable command id. Recovery replays a possibly sent
    command even if the profile version or entitlement changed. Apply a global
    success only against the accepted local profile version and previous
    alias; if that is no longer allowed, fail the operation and enqueue a
    conditional release of the new alias in one transaction — never leave a
    paid slug on a downgraded profile. Downgrade cleanup and this compensation
    are both release requests on the same retryable protocol.
- Migration moves a whole `country_shard`, never one account, and is not built
  ([design, section 10](../docs/shard-design/README.md)). It stops writes to
  the number, copies its rows, reliability ledgers, and files, verifies the
  copy, and changes the tenant of the number in the directory. A stale caller
  then gets CS-MSG-002. Never reuse account-deletion cascades for migration
  cleanup.

## Reads and privacy

- A tenant resolves a handle, alias, or Org domain in the global directory,
  and from its own rows when the directory does not answer, so work inside one
  tenant continues. For a remote result it requests the permitted read-only
  representation from the home tenant over the mesh.
- Before returning an authenticated-only representation, the home tenant
  verifies that the calling tenant of the mTLS certificate homes the viewer.
  It takes the number of the viewer's DID from the stored entry, else from the
  directory, and the caller must hold that number. A directory that does not
  answer then costs none of the caller's deadline (CS-CPY-003). The local Hub
  API sends the viewer DID and permanent handle from its session. The relay
  compares the handle with its own user; no peer read uses or checks it.
- Every peer read that only one account's tenant may make checks the caller the
  same way, for a Hub user or an Org (`callerHolds` in
  `backend/handlers/mesh`). It loads the table before a refusal (CS-MSG-003).
  When it cannot tell, it answers that the tenant is unavailable.
- Return only fields allowed for that audience. Complete work email addresses,
  exact verification instants, credentials, security state, and private
  account settings never cross the mesh.
- Do not persist remote profile shadows. Route caches hold routing metadata
  only.

## Verification

- Test command loss before and after send, lost responses, duplicate and
  changed-digest delivery, recovery-worker replay, a stale table, a number
  that moves during a retry, out-of-order events, directory outage, and
  receiver outage.
- Assert every committed mutation has exactly one audit event and one
  replayable outcome, and retries create no duplicate business rows or audit
  events.
- Exercise certificate rejection, tenant-identity mismatch, a number that the
  caller does not hold, and the absence of private fields on every mesh
  response.
