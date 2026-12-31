# Country shards

Applies to `country_shard` numbers, the country table, every write to a tenant
database, encryption keys of stored rows, the account lookup before sign-in,
and messages between accounts. The reasons are in
[`../docs/shard-design/README.md`](../docs/shard-design/README.md); read it only
when a task names a section. Mesh protocol rules are in
[`federation.md`](federation.md).

## Words and numbers

- **CS-GEN-001** A `country_shard` is all accounts of one data country in one
  tenant. Its number (`country_shard_id`, `integer`) is positive, permanent,
  and never used again. The number of an account never changes.
- **CS-GEN-002** A tenant has at most one `country_shard` for a country. A
  country can have one in several tenants. Every country has at least one.
- **CS-GEN-003** The data country is the primary country selected at signup.
  `resident_country` of a Hub user and `country` of an Org start with it. A
  later edit changes only those fields and moves no data.
- **CS-GEN-004** No API response, portal, email, or signed link shows a
  number. Users see the data country and the location of the tenant.

## Country table

- **CS-TAB-001** `country-table.json` in each environment holds `defaultTenant`,
  `tenants` (ordered: `tenantId`, `location`, `hostingCountry`,
  `hubSignupEnabled`, `orgSignupEnabled`) and `countries` (`country`, `tenants`:
  one or more tenant ids). It lists every country that signup accepts.
  `location` is a lowercase slug, unique in the file, with a display name in
  every portal and email locale.
- **CS-TAB-002** The portal tables hold the same data and `apiOrigin`. A test
  compares them with the backend file of the same environment.
- **CS-TAB-003** `global-coordinator country-shards apply -table <file>` adds
  one directory row for each missing (country, tenant) pair, with an audit
  event. It never changes or deletes a row. `check` compares both lists and
  exits nonzero on any difference. Every deployment runs `check`; development,
  CI, staging, and profiling run `apply` first. In production an operator runs
  `apply`. No admin of a tenant can do it.

## Directory

- **CS-DIR-001** `country_shards` in the directory holds the number (identity
  column), data country, tenant, and version. (Data country, tenant) is unique.
  The version increases by one when the tenant changes, and only then. Rows are
  never deleted and the number and the country never change (trigger).
- **CS-DIR-002** `hub_principals` and `org_principals` hold `country_shard_id`
  in place of `home_tenant_id`. The caller of a command is authorized when the
  account's `country_shard` is in the caller's tenant.
- **CS-DIR-003** Every answer about an account carries `country_shard_id` and
  `country_shard_version`, never a tenant id. `list-country-shards` returns the
  full table.
- **CS-DIR-004** `global_command_ledger` stores the caller's
  `country_shard_id`. A replay from another tenant that now holds the number is
  the same caller.

## Copy in each tenant

- **CS-CPY-001** Each tenant stores the full `country_shards` table and keeps it
  in memory. It loads it from the directory at start, on a timer, and after an
  answer with an unknown number or a higher version. A tenant with a stored copy
  starts and works while the directory is down.
- **CS-CPY-002** `account_country_shards` stores the number of each remote
  account that the tenant looked up. An entry does not expire. The handler of
  `hub-account-deleted` deletes it. It holds no email hash, handle, or domain.
- **CS-CPY-003** Stored commands and events, and reads of a remote account, work
  without the directory when both tenants know both accounts. A lookup by
  handle, alias, or domain needs the directory, except for a local account,
  which resolves from its own row.

## Tenant tables

- **CS-TBL-001** Every table that holds data of an account, and every shared
  ledger, outbox, and signup table, has `country_shard_id integer NOT NULL
  DEFAULT vetchium.current_country_shard_id()`, last in the primary key and in
  each foreign key between these tables. Admin accounts, plans, permissions,
  catalogs, signup domain lists, `country_shards`, and `account_country_shards`
  have none. `make migration-check` fails on a table that is in neither list.
- **CS-TBL-002** `idempotency_ledger` and `audit_events` accept 0 for a row that
  belongs to no account. A constraint refuses 0 everywhere else.
- **CS-TBL-003** An `ON CONFLICT` target that is a primary key names
  `country_shard_id` last. Uniqueness of another value (an email address, a
  domain) keeps its own index without the number.
- **CS-TBL-004** A row about an account of another tenant or another
  `country_shard` stores that account's number, in a column that ends in
  `_country_shard_id`. No row and no payload stores the tenant of an account.
  `audit_events.tenant_id` records where the event occurred; no list filters on
  it.
- **CS-TBL-005** A key that two tenants can both create is a UUID, never an
  identity column.

## Writes

- **CS-WRT-001** Every write to the tenant database runs in a transaction that
  names one number with `vetchium.use_country_shard(n)`. In Go, open it with
  `backend/internal/shardtx`; no other package calls `Begin` on a tenant pool,
  and no write query runs on pool-bound Queries. An analyzer in
  `make test-go-static` enforces both.
- **CS-WRT-002** A signed-in request uses the number of its account from the
  session identity. Signup uses the number of the requested data country. A
  request that matches no account, and an admin's request, use 0. A request
  that matches no account answers like one that does.
- **CS-WRT-003** An audit event about an account uses that account's number,
  also when an admin or a worker acts. With an admin's idempotency row it can
  share a transaction: the row passes 0 explicitly.
- **CS-WRT-004** PostgreSQL refuses, for the application role, a row whose
  number differs from the transaction's (except 0 in the two ledgers), a write
  without a number, a change of a row's number, and a second number in one
  transaction. The checks are row triggers on every table with a
  `country_shard_id` except `country_shards` and `account_country_shards`, so
  `COPY` and cascades run them and logical replication does not. A new table
  joins by the loop at the end of the migration. A writer that they refuse is
  wrong: correct it, never exclude its table or name a second number.
- **CS-WRT-005** A worker job uses one transaction for each `country_shard`. It
  first reads which numbers have due rows, then takes a bounded batch for each,
  filtered on `country_shard_id`. One failing number does not stop the others.

## Encryption

- **CS-KEY-001** `country_shard_keys` holds one random 32-byte key for each
  number and portal (`hub`, `orgs`), encrypted by that portal's root key of the
  tenant. The subkeys for TOTP secrets, email payloads, idempotent responses,
  signup payloads, operation results, and code digests derive from it. A value
  is encrypted and read with the key of its own row's number.
  `backend/internal/shardkeys` holds the keys:
  - the encrypted key is bound to its portal and number;
  - a process creates the missing key of a held number at start, after each
    table refresh, and before it first encrypts for that number. Reading a
    stored value never creates one;
  - two processes that start together keep the key that was stored first;
  - a stored key that does not open is an error. Nothing replaces it, and no
    log holds a key.
- **CS-KEY-002** Rows with 0 and the secrets of admins use the tenant's key.
  Pagination and object ids keep the tenant's key: neither is read by another
  tenant.

## Signup

- **CS-SGN-001** Hub signup and the first step of Org signup ask for the primary
  country. With one tenant the form states the location where data is stored.
  With several it asks for the location instead. The form says that the country
  where the person lives, or where the Org is based, decides where the data is
  stored, and nothing about later edits. The pages after the form do not repeat
  the location.
- **CS-SGN-002** A signup request carries `data_country`. A tenant refuses one
  that it does not hold (`signup-country-not-available`).
- **CS-SGN-003** A repeated request with another country ends the old request in
  its own transaction and creates a new one. A Hub request whose completion has
  started stays, with the same answer.
- **CS-SGN-004** An emailed link names `country` and `location`, always both,
  and never a tenant id or a number. The email to an address that already has an
  account names the data country and the location of that account.

## Sign-in

- **CS-LOG-001** Hub sign-in and forgot password ask for the email address. Org
  sign-in and forgot password ask for the domain and the email address. No
  screen asks for a tenant or a country, except by CS-LOG-006. Hub user search
  still asks for one.
- **CS-LOG-002** The portal calls the lookup of `defaultTenant`, then of the
  next tenant in table order when one does not answer or cannot reach the
  directory. It then sends the password only to the tenant in the answer, which
  must be in its own table. It looks up on every request and never skips this
  for a remembered tenant. Only the sign-in at the end of a signup uses the
  tenant of its link.
- **CS-LOG-003** `find-hub-account` always answers with a tenant. For an unknown
  address it is made up: a keyed hash of the email digest over the ordered
  tenants of the table. Known and unknown addresses do the same work. The
  address of an unfinished email change is found like the current one. The
  address is never stored or logged.
- **CS-LOG-004** `find-org` answers with the tenant for a domain, or
  `org-domain-unknown`. A released domain still finds its last Org until another
  Org that claims it becomes active. For signup and every other lookup a
  released domain is free.
- **CS-LOG-005** Both lookups have a rate limit for each network address, in
  Traefik.
- **CS-LOG-006** When no tenant reaches the directory, every address gets the
  same failure, and the page asks for the data country, and for the location
  when the country has several tenants.

## Messages

- **CS-MSG-001** A command or an event names the number of the sending account
  and one destination number. The sender finds the tenant from its copy at each
  attempt.
- **CS-MSG-002** A tenant refuses a message for a number that it does not hold
  with `421 federation-authority-misdirected`. The sender loads the table again
  and repeats the message.
- **CS-MSG-003** The receiver checks that the sending account has the number in
  the message (stored entry, else the directory), and that this number is in the
  tenant of the mTLS certificate. When the second check fails it loads the table
  again first. When the directory does not answer it returns a temporary error
  and stores no result.
- **CS-MSG-004** Receipts and ledgers remember the source number, never the
  source tenant. The same message from another tenant that now holds the number
  is a duplicate, not a conflict.
- **CS-MSG-005** Two accounts with different numbers in one tenant use the same
  commands and events as two tenants, in process, with one transaction for each
  number. Two accounts with one number may share a transaction.
- **CS-MSG-006** A new post sends one event to each `country_shard` that has
  followers.

## Verification

- Every tenant in CI holds at least two countries, and one country has two
  tenants.
- A test copies one country's rows and files to an empty tenant and compares
  both sides (R4 of the design): `playwright/degraded/country-copy.spec.ts`. A
  new table or file type must pass it without a change to the test. It finds
  the tables and buckets from the catalog: name the table of a bucket `<name>s`
  `vetchium.<name>_objects` (`-` becomes `_`), with `object_id`,
  `content_sha256`, `state` (`uploading` before the file is stored), and
  `delete_requested_at`.
