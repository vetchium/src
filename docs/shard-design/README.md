# Data country and country_shard

Status: design of 2026-12-26. Nothing in this document is built.

## 1. Requirements

| # | Requirement |
| --- | --- |
| R1 | At signup, a Hub user selects a **data country**. The person who signs up an Org selects one for the Org. Nobody selects or sees a `country_shard`. |
| R2 | Vetchium maps the data country to a tenant. |
| R3 | One tenant can hold several countries, and one country can have several tenants. |
| R4 | A later project can migrate a country to another tenant, for example France to a new tenant in France. No choice in this design prevents that migration. |

**Out of scope:** the migration itself. Each tenant has its own admins, so a
migration needs the admins of two tenants to work together. A separate document
must define that procedure and its tools.

## 2. Words

| Word | Meaning |
| --- | --- |
| Data country | The country that the user selects at signup for their data |
| Tenant | One isolated installation in one location: PostgreSQL, SeaweedFS, APIs, workers, and Admin portal |
| `country_shard` | All accounts of one data country in one tenant. It has a permanent number. |
| Account | A Hub user or an Org |
| Directory | The global database of `global-coordinator`. It finds accounts. |
| Country table | The list that the portals load: country, location, tenant |

## 3. The design in short

- Each tenant has **one `country_shard` for each country that it holds**.
- Each row that belongs to an account stores the `country_shard` number.
- Other tenants refer to an account by its `country_shard` number. They do not
  store its tenant.
- The directory records which tenant holds each `country_shard`.

A migration can then copy a country's rows by one number. No row in another
tenant changes.

### Example

The tenants `usa1`, `ind1`, and `deu` exist today. `sgp` also exists and is not
in the example. The tenants `usa2`, `usa3`, `ind2`, and `fra`, the locations,
and all numbers are invented for this document.

```mermaid
flowchart LR
  US["United States"]
  IN["India"]
  DE["Germany"]
  FR["France"]
  IT["Italy"]
  subgraph usa1["Tenant usa1, US East"]
    s301["country_shard 301<br/>United States"]
  end
  subgraph usa2["Tenant usa2, US Central"]
    s302["country_shard 302<br/>United States"]
  end
  subgraph usa3["Tenant usa3, US West"]
    s303["country_shard 303<br/>United States"]
  end
  subgraph ind1["Tenant ind1, India West"]
    s201["country_shard 201<br/>India"]
  end
  subgraph ind2["Tenant ind2, India South"]
    s202["country_shard 202<br/>India"]
  end
  subgraph deu["Tenant deu, Germany"]
    s101["country_shard 101<br/>Germany"]
    s102["country_shard 102<br/>France"]
    s103["country_shard 103<br/>Italy"]
  end
  US --> s301
  US --> s302
  US --> s303
  IN --> s201
  IN --> s202
  DE --> s101
  FR --> s102
  IT --> s103
```

| Country | Tenants | `country_shard` numbers |
| --- | --- | --- |
| United States | `usa1`, `usa2`, `usa3` | 301, 302, 303 |
| India | `ind1`, `ind2` | 201, 202 |
| Germany | `deu` | 101 |
| France | `deu` | 102 |
| Italy | `deu` | 103 |

### Inside one tenant

All countries of a tenant share its servers. The number separates their data.

```mermaid
flowchart TB
  dir[("Directory<br/>101, 102, 103 are in deu")]
  subgraph deu["Tenant deu, in Germany"]
    api["APIs and workers"]
    db[("PostgreSQL<br/>each row has 101, 102, or 103")]
    files[("SeaweedFS<br/>each object key starts with<br/>101, 102, or 103")]
    backup[("Backups<br/>stay in Germany")]
    api --> db
    api --> files
    db --> backup
    files --> backup
  end
  api -->|"find an account"| dir
```

## 4. Rules

1. Every country has at least one tenant. A country without a tenant of its
   own, for example Brazil, has a `country_shard` in the tenant of another
   country.
2. A `country_shard` has one data country and is in one tenant.
3. A tenant has at most one `country_shard` for each country. The directory
   refuses a second one.
4. The number is permanent and is never used again. The number of an account
   never changes.
5. An operator adds a country to a tenant: one row in the directory and one row
   in the country table. An admin of one tenant cannot do it.
6. The data country is a separate field from `resident_country`. A profile edit
   does not change it.
7. No transaction changes the rows of accounts with different `country_shard`
   numbers.
8. The standby databases and the backups of a tenant stay in the country where
   the tenant is.

### Why a number, and not the country or the tenant

| Reference stored in other tenants | Problem |
| --- | --- |
| Tenant | It changes in a migration, so rows in every other tenant would be wrong |
| Country | The United States is in three tenants, so the country does not find the account |
| `country_shard` number | None. It never changes and it finds one tenant. |

### Why one for each country in a tenant

- All rows of a tenant are in the same database. A second number for the same
  country makes nothing faster.
- A migration moves all accounts of the country out of the tenant. A second
  number would move at the same time.

## 5. What the user selects

| Case | The user selects |
| --- | --- |
| The country has one tenant. This is true for every country at launch. | The data country only |
| The country has several tenants | The data country, then the location: US East, US Central, or US West |

```mermaid
flowchart TB
  start["Select the data country"] --> q{"How many tenants<br/>has this country?"}
  q -->|"One: France"| deu["Tenant deu<br/>country_shard 102"]
  q -->|"Several: United States"| loc["Select the location"]
  loc -->|"US East"| u1["Tenant usa1<br/>country_shard 301"]
  loc -->|"US Central"| u2["Tenant usa2<br/>country_shard 302"]
  loc -->|"US West"| u3["Tenant usa3<br/>country_shard 303"]
```

US East, US Central, and US West are different places with their own servers.
Each one is therefore a tenant.

Add a second tenant for a country when one tenant cannot hold it, or when a
measurement shows that distance makes pages too slow. The costs are:

| Cost | Reason |
| --- | --- |
| One more question at signup and at sign-in | The portal must know the tenant before it sends the password. The browser can remember the last choice. |
| A wrong choice stays | A person who moves from New York to California needs an account migration |
| More work between tenants | A follow or an application between US East and US West goes through the mesh |
| Uneven load | Most users can select the same location |
| More operations | Each tenant has its own database, backups, admins, and upgrades |

## 6. Signup and sign-in

| Screen | Today | New |
| --- | --- | --- |
| Hub signup | The user selects a country and a tenant | The user selects the data country |
| Org signup | The person selects a tenant | The person selects the Org's data country |
| Hub sign-in | The user selects a tenant | The user selects their data country. The portal finds the tenant. |
| Org sign-in | The Org user selects a tenant | The Org user selects the Org's data country. The portal finds the tenant. |
| Email links | The link names the tenant | The link names the data country |

- When a country has several tenants, these screens also ask for the location,
  and email links also name the location.
- The signup page shows the country where the tenant is. For example, data of
  France is stored in Germany today.
- The signup page also tells the user that a profile edit does not change the
  data country.
- Each signup and sign-in request carries the data country. A tenant refuses a
  signup for a country that it does not hold.
- A wrong data country at sign-in gives the same answer as a wrong password.
  This is true even when one tenant holds both countries. Each user then signs
  in with the correct country, and sign-in also works after a migration.
- An email address has one Hub account in all tenants. When a person signs up
  for the Hub again, the email to that address names the data country and the
  location of the existing account.
- Hub user search and Opening search also ask for a tenant today. That choice
  says where to search, and not where data is stored. This design does not
  change it.

## 7. Data model

### Directory

| Table | Columns | Rows |
| --- | --- | --- |
| `country_shards` | number, data country, tenant, version | One for each `country_shard`: a few hundred at most |
| Accounts: `hub_principals`, `org_principals` | account ID, `country_shard_id` | One for each account |

- `country_shard_id` replaces `home_tenant_id` in the accounts tables. Handles,
  aliases, Org domains, and keyed email hashes stay in their own tables.
- (data country, tenant) is unique in `country_shards`.
- The version increases when the tenant changes.
- `global_command_ledger` stores the caller's `country_shard` number in place of
  `caller_tenant_id`.

Two lists name the tenant of a country: `country_shards` and the country table
of the portals. The country table is deployment configuration, as
`signup-regions.json` is today. A deployment check compares the two lists. A
migration must change both.

### Each tenant keeps a copy of `country_shards`

- Each tenant stores the full `country_shards` table in its own database and
  keeps it in memory. It loads the table again after an answer that shows an
  old version, and on a timer.
- Each tenant also stores the number of each remote account that it has looked
  up in the directory. The number never changes, so an entry does not expire. A
  migration does not copy these entries, because the new tenant can look them
  up again. The deletion of an account must delete its entry in every tenant.
- A tenant does not copy the accounts tables. Such a copy would put the account
  IDs and email hashes of every country in every tenant.

When the directory is down:

| Work | Result |
| --- | --- |
| Work inside one tenant, also after a restart | Continues |
| Stored commands and events, when both tenants know both accounts | Continue |
| Stored commands and events, when one tenant does not know an account | Wait, and are sent again |
| A new request that names a remote account by a handle, alias, or domain that the tenant must look up | Fails, and the user can try again |
| Reads of a remote profile or post | Work when both tenants know the accounts. Otherwise the item is not available. |
| Signup, a new handle or alias, an email change, an Org domain change | Stops |

### Tenant database

| Change | Reason |
| --- | --- |
| Add `country_shard_id` to 111 of the 131 tables | All rows of a country can be found and copied |
| Put `country_shard_id` last in the primary key, and in foreign keys between these tables | PostgreSQL can filter a live copy only by [replica identity columns](https://www.postgresql.org/docs/19/logical-replication-row-filter.html). A child row always has the number of its parent. |
| Replace the stored tenant ID of another user with `country_shard_id`, in nine tables | Rows in other tenants stay correct after a migration |
| In federation tables and message payloads, replace the tenant of the source, of the destination, and of any other account with `country_shard_id` | A message that is sent again after a migration comes from another tenant, but from the same number |
| Replace three `bigint` identity columns with UUIDv7 | Two tenants can create the same `bigint` |

The 131 tables:

| Tables | Count | `country_shard_id` |
| --- | ---: | --- |
| `hub_users`, `orgs`, and the tables that reference them, directly or through another table | 93 | Yes |
| Shared ledgers, outboxes, signup tables, count deltas, `audit_events`, and `org_conversations` | 18 | Yes |
| Admin accounts, plans, permissions, tag catalogs, and signup domain lists | 20 | No. They belong to the tenant. |

- The nine tables are `hub_relationships`, `hub_relationship_copies`,
  `hub_timeline_entries`, `hub_user_mutes`, `hub_posts`, `hub_post_quotes`,
  `hub_post_repeats`, `hub_reply_texts`, and `hub_post_replies`.
- The federation columns are in `federation_command_ledger`,
  `federation_inbox`, `federation_outbox`, `federation_outbox_history`, and
  `federation_tenant_event_watermarks`. The payload fields are
  `follower_tenant_id`, `owner_tenant_id`, and `author_tenant_id`.
  `hub_signup_completions.conflicting_home_tenant_id` changes in the same way.
- The three `bigint` columns are in `hub_follow_log`, `hub_post_count_deltas`,
  and `hub_user_count_deltas`. The two delta tables have no primary key today.
  They get one.
- Shared ledgers also hold rows of admins, for example an admin's idempotency
  record. Those rows use the number 0. A migration never copies them.
- An audit event about an account uses the number of that account, also when an
  admin did the action.
- `audit_events.tenant_id` records where the event occurred, and a migration
  does not change it. The Admin audit list must not filter on it, or the new
  tenant does not show the copied events.

### Writes name their `country_shard`

- Each write transaction on account data names one `country_shard`. The column
  `country_shard_id` takes its default value from it.
- The database refuses a row with a different number, except 0. This finds code
  that writes to the wrong country.
- One transaction can then write an admin's idempotency record with 0 and the
  audit event of an account with 102.
- A worker job uses one transaction for each `country_shard`.

### Encryption

- TOTP secrets and stored payloads use one random key for each `country_shard`.
  The tenant's root key encrypts that key.
- Today `DeriveKey` in `backend/internal/credentials` includes the tenant ID.
  Another tenant cannot read the secrets that it encrypts.

### Files

- Each object key starts with the `country_shard` number, so the files of a
  country can be listed.
- Object IDs do not contain the tenant.

## 8. Messages between accounts

Marie is in `usa3`. Paul selected France and is in `deu`. Marie follows Paul:

```mermaid
sequenceDiagram
  participant U as Tenant usa3
  participant G as Tenant deu
  U->>U: Read Paul's number: 102
  U->>U: Find the tenant of 102: deu
  U->>G: Command: Marie (303) follows Paul (102)
  G->>G: Store: follower Marie is in 303
  G-->>U: Accepted
  U->>U: Store: Marie follows Paul, who is in 102
```

- A command or an event names one destination `country_shard`. The sender finds
  the tenant from `country_shards` at each attempt.
- A new post sends one event to each `country_shard` that has followers. Today
  it sends one event to each tenant (PST-TL-003).
- A tenant refuses a message for a `country_shard` that it does not hold. For
  commands, the answer `421 federation-authority-misdirected` exists today. The
  sender loads `country_shards` again and repeats the message.
- Two accounts with different numbers in the same tenant use the same commands
  and events as two accounts in different tenants. The tenant calls itself in
  process, with one transaction for each number.
- Two accounts with the same number can keep the shortcut of today: both sides
  in one transaction.

### How the receiver checks the sender

A tenant must not send a message for an account that it does not hold. The
receiver makes two checks:

1. The sending account has the number in the message. The receiver uses its
   stored entry, or asks the directory for a new account.
2. The number is in the tenant that the mTLS certificate names. The receiver
   uses its copy of `country_shards`.

When check 2 fails, the copy can be old. The receiver loads `country_shards`
again before it refuses. When the directory does not answer, the receiver
returns a temporary error and stores no result, and the sender repeats the
message. A final refusal needs a current table.

## 9. What a later migration needs

France can later get its own tenant, `fra`:

```mermaid
flowchart LR
  subgraph before["Before"]
    direction TB
    m1["usa3: Marie follows Paul in 102"]
    d1[("Directory<br/>102 is in deu")]
    g1["Tenant deu<br/>101 Germany<br/>102 France<br/>103 Italy"]
    m1 --> d1 --> g1
  end
  subgraph after["After"]
    direction TB
    m2["usa3: Marie follows Paul in 102<br/>(same row)"]
    d2[("Directory<br/>102 is in fra")]
    f2["Tenant fra<br/>102 France"]
    g2["Tenant deu<br/>101 Germany<br/>103 Italy"]
    m2 --> d2 --> f2
  end
  before ==>|"Copy 102, then change<br/>the directory and the country table"| after
```

This table is the check for R4. Each row names a choice that would break a
migration, and the choice in this design.

| A choice that breaks a migration | This design |
| --- | --- |
| Accounts of several countries under one number | One data country for each `country_shard` |
| Rows without an owner, such as `idempotency_ledger` today | `country_shard_id` in every owned table and shared ledger |
| A stored tenant ID for another user | A `country_shard` number |
| A number that two tenants can both create | UUIDv7 |
| A secret that only one tenant can read | One key for each `country_shard` |
| Files that cannot be listed by country | The number in the object key |
| A data country that changes with a profile edit | A separate field |
| A message that fixes the tenant when it is created | The tenant is found at each attempt |
| A receipt that remembers the tenant of the sender | It remembers the `country_shard` of the sender |
| An event for several countries, which can later be in different tenants | One destination `country_shard` for each event |
| A user who must know the tenant | The user selects a country, and a location only when the country has several |

A migration can add these items later, without a change to stored rows:

- the procedure between the admins of both tenants;
- the copy tool, the comparison of row counts and checksums, and a way to stop
  writes and hide a `country_shard` in one tenant;
- the answer to a browser that still has the old country table;
- the rules for sessions, for old backups, and for the deletion of the old copy.

The migration document must also decide what "all data of a country" means. Some
data about a French person belongs to somebody else. For example, an
application to an Indian Org belongs to that Org and is stored in India.

## 10. Costs and limits

| Cost or limit | Response |
| --- | --- |
| 111 tables and their foreign keys change | Do it before launch, while all data is disposable |
| 307 of 688 queries insert rows and need a number | Use the column default |
| Each write has one more check | Measure it in the profiling environment |
| A post with followers in 30 countries of `deu` sends 30 events to `deu`, not one | One relay call carries a batch of events. Measure it in the profiling environment. |
| A tenant becomes full | Stop signups in it early, and send new users to another tenant of the country. Existing accounts stay, and their data still grows. |
| Half of a `country_shard` cannot move | Each moved account needs a new number, and other tenants store the old one. Not in this design. |
| Two tenants of one country cannot become one tenant | The tenant would hold two numbers for the country, against rule 3. The rule is one constraint in the directory, so a later project can remove it. |
| A user cannot change the data country or the location | It needs a migration of one account. Not in this design. |
| A country splits, for example the United Kingdom | The accounts must go to new numbers one at a time. Not in this design. |

## 11. Alternatives

### How accounts are divided

| Option | Why not |
| --- | --- |
| Several shards for one country in a tenant | They move together and are in the same database (section 4) |
| The user selects the shard | A shard is an internal number. A location is a tenant (section 5). |
| Store only the country code in each row | It does not find the tenant when a country has several |
| One tenant for each country | About 250 tenants, and most are almost empty. Each one needs servers, backups, admins, and upgrades. |
| Add `country_shard_id` when the first migration is planned | Every tenant would then change 111 tables with live data |

### Which database

| Option | Why not |
| --- | --- |
| One distributed database, such as YugabyteDB, for all tenants | One fault can stop every country, and a country cannot leave the system |
| MySQL | Its live copy [selects databases and tables](https://dev.mysql.com/doc/refman/8.4/en/replication-rules.html), and cannot select rows |
| SQLite, one file for each country | One writer at a time, and all programs must run [on the same host](https://www.sqlite.org/wal.html) |
| A storage engine that we write | We would have to build, test, and operate a database before launch |
| PostgreSQL with NATS and Valkey | The outbox and the delta tables already do this work. Two more servers in each tenant need a measured reason. |

The design keeps PostgreSQL. It saves a row, its audit event, and its outbox
event in one transaction, and it can copy selected rows while users work.

## 12. Build order

All steps are before launch.

| Step | Work | Done when |
| --- | --- | --- |
| 1 | `country_shards` in the directory, and a copy in each tenant | The directory refuses a second number for a country in a tenant. A tenant restarts with its copy while the directory is down. |
| 2 | `country_shard_id`, new keys, encryption keys, and object key prefixes | All tests pass with two countries in each tenant |
| 3 | Signup and sign-in use the data country | No signup or sign-in screen asks for a tenant. A wrong country is refused, also inside one tenant. |
| 4 | Commands and events use `country_shard` numbers | Mesh tests pass with an old copy of `country_shards`, with the directory down, and with a repeated message from another tenant that now holds the number |
| 5 | Writes name their `country_shard` | A write without a number fails in every test |
| 6 | CI test: copy the rows and files of one country to an empty tenant, then compare | Everything of that country arrives, and nothing of another country |

Step 6 is the proof of R4. It is a test, not a migration tool.

## 13. Decisions to confirm

| # | Question | Used in this document |
| --- | --- | --- |
| 1 | Can the data country differ from the country where the person lives? | Yes |
| 2 | Does a wrong data country at sign-in look the same as a wrong password? | Yes. The portal cannot tell the user which one is wrong. |

## 14. Tested and not tested

A test on 2026-12-22 copied the rows of one shard number between two PostgreSQL
19.0 containers on one laptop, while eight clients wrote.

| Check | Result |
| --- | --- |
| Size | 200 users, 200,000 Timeline rows, about 19,000 posts |
| Counts and checksums of the five copied tables | Identical |
| Rows of another number in the new database | 0 |

The test shows that PostgreSQL can copy rows by one number while users work.
Not tested: files, encryption keys, a country of real size, and the cost of the
check on each write.
