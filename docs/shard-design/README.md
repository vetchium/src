# Data country, country_shard, sign-in, and Opening search

Status: design of 2026-12-26. Nothing in this document is built.

## 1. Requirements

| # | Requirement |
| --- | --- |
| R1 | At signup, a Hub user selects one **primary country**. The page explains that Vetchium stores the account's data for that country. The person who signs up an Org selects one for the Org. Nobody selects or sees a `country_shard`. |
| R2 | Vetchium maps the data country to a tenant. |
| R3 | One tenant can hold several countries, and one country can have several tenants. |
| R4 | A later project can migrate a country to another tenant, for example France to a new tenant in France. No choice in this design prevents that migration. |
| R5 | Sign-in does not ask for a tenant or a country, except when the directory is down. |
| R6 | A Hub user can search the Openings of all tenants, for any work country and for remote work. |

**Out of scope:** the migration itself. Each tenant has its own admins, so a
migration needs the admins of two tenants to work together. A separate document
must define that procedure and its tools.

## 2. Words

| Word | Meaning |
| --- | --- |
| Data country | The primary country selected at signup. It decides where the account's data is stored. |
| Tenant | One isolated installation in one location: PostgreSQL, SeaweedFS, APIs, workers, and Admin portal |
| `country_shard` | All accounts of one data country in one tenant. It has a permanent number. |
| Account | A Hub user or an Org |
| Directory | The global database of `global-coordinator`. It finds accounts. |
| Work country | The country where the person in an Opening works. It does not decide where the Opening is stored. |
| Country table | The list that the portals load: country, location, tenant |

## 3. The design in short

- Each tenant has **one `country_shard` for each country that it holds**.
- Each row that belongs to an account stores the `country_shard` number.
- Other tenants refer to an account by its `country_shard` number. They do not
  store its tenant.
- The directory records which tenant holds each `country_shard`.
- Sign-in asks the directory for the tenant of the account.
- An Opening search asks every tenant and merges the answers. No tenant keeps a
  permanent copy of another tenant's Openings.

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

### Databases, files, and connections

All countries of a tenant share its servers. The number separates their data:
101, 102, and 103 are rows in the same tables of one PostgreSQL database.

```mermaid
flowchart TB
  priya["Priya's browser<br/>India, 201"]
  dir[("Global directory<br/>201 is in ind1<br/>101, 102, 103 are in deu")]
  paul["Paul's browser<br/>France, 102"]
  subgraph ind1["Tenant ind1, in India"]
    apii["APIs and workers"]
    dbi[("PostgreSQL<br/>201 India")]
    fi[("SeaweedFS files<br/>201 India")]
    bi[("Backups<br/>stay in India")]
    apii --> dbi
    apii --> fi
    dbi --> bi
    fi --> bi
  end
  subgraph deu["Tenant deu, in Germany"]
    apid["APIs and workers"]
    dbd[("PostgreSQL<br/>101 Germany<br/>102 France<br/>103 Italy")]
    fd[("SeaweedFS files<br/>101 Germany<br/>102 France<br/>103 Italy")]
    bd[("Backups<br/>stay in Germany")]
    apid --> dbd
    apid --> fd
    dbd --> bd
    fd --> bd
  end
  priya --> apii
  paul --> apid
  apii --> dir
  apid --> dir
  apii <-->|"commands, events, reads"| apid
```

| Connection | What passes |
| --- | --- |
| Browser to its own tenant | All work of a signed-in user |
| Browser to any tenant | The lookup before sign-in |
| Browser to the file host of another tenant | A picture, a logo, or an offer letter, with a signed link that expires after a short time |
| Tenant to directory | Which tenant holds an account, a handle, or a domain |
| Tenant to tenant, through the APIs | Follows, applications, reads of posts and profiles, Opening searches |
| APIs to PostgreSQL and SeaweedFS | Only inside one tenant |

No tenant connects to the database, the files, or the backups of another
tenant.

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
6. The data country is a separate field from `resident_country`. At signup, both
   get the primary country. The `country` field of an Org starts in the same
   way. A later edit changes only `resident_country` or `country`, and no data
   moves.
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
| One more question at signup | The portal must know the tenant before it sends the form. Sign-in does not ask. |
| A wrong choice stays | A person who moves from New York to California needs an account migration |
| More work between tenants | A follow or an application between US East and US West goes through the mesh |
| Uneven load | Most users can select the same location |
| More operations | Each tenant has its own database, backups, admins, and upgrades |

## 6. Signup and sign-in

| Screen | Today | New |
| --- | --- | --- |
| Hub signup | The user selects a country and a tenant | The user selects the primary country |
| Org signup | The person selects the Org's country and a tenant | The person selects the Org's primary country |
| Hub sign-in and forgot password | The user selects a tenant | The user enters the email address. The portal finds the tenant. |
| Org sign-in and forgot password | The Org user selects a tenant | The Org user enters the Org domain and the email address. The portal finds the tenant from the domain. |
| Email links | The link names the tenant | The link names the data country and the location |

### Signup

- When the country has several tenants, signup also asks for the location.
- Org signup asks for the country in its first step, because that step selects
  the tenant. Today it asks at completion.
- The page shows the country where the tenant is. For example, data of France is
  stored in Germany today.
- The page tells the user that a later profile edit does not move the data.
- The signup request carries the data country. A tenant refuses a signup for a
  country that it does not hold.
- A person can repeat the signup request with another country, for example to
  correct a mistake. The tenant then ends the old request in its own transaction
  and makes a new one, because a row never changes its number. As today, a Hub
  request stays when its completion has started, and the person gets the same
  answer.
- An email address has one Hub account in all tenants. When a person signs up
  for the Hub again, the email to that address names the data country and the
  location of the existing account.
- An email link always names the location, also when the country has one tenant.
  A second tenant can open while the link is valid.

Hub user search still asks for the tenant to search. This design does not change
it.

### Sign-in: find the tenant first

The browser first asks which tenant holds the account. It then sends the
password only to that tenant.

```mermaid
sequenceDiagram
  participant B as Paul's browser
  participant A as Any tenant, here ind1
  participant D as Directory
  participant H as Home tenant deu
  B->>A: Which tenant has this email address?
  A->>D: Which tenant has this email hash?
  D-->>A: deu
  A-->>B: deu
  B->>H: Email address and password
  H-->>B: Session token of deu
```

- The browser asks the default tenant of the country table. When that tenant
  does not answer, or cannot reach the directory, the browser asks the next one.
- The browser accepts only a tenant that is in its own country table.
- Every sign-in and forgot-password request does the lookup. The browser does
  not skip it for a remembered tenant, because two people with accounts in
  different tenants can use one browser. One exception stays as today: the
  sign-in at the end of a signup uses the tenant of the emailed link.
- The tenant that does the lookup does not store or log the email address.
- For a Hub user, the lookup uses the keyed email hash. During a change of the
  account email, the lookup finds the old and the new address.
- A session token is valid only in the tenant that made it, as today.

For an Org, the lookup uses the Org domain:

- For an unknown domain, the page says that no Org uses it. Org signup already
  shows this, so a made-up answer would hide nothing.
- Today the directory deletes the domain of an Org that fails its domain checks.
  The directory must keep the domain with its Org and mark it as released. The
  users of the suspended Org can then sign in and run the check again.
- Only sign-in and forgot password find a released domain. For Org signup and
  every other lookup, the domain is free. The released entry stays while another
  Org only reserves the domain during its signup. It ends when that Org becomes
  active. When the reservation expires, the released entry still works.
- After another Org claims the domain, the lookup finds only the new Org. The
  old Org stays suspended today until it can prove another domain, which is not
  built. That feature must also restore its sign-in.

### What the lookup shows about a Hub account

For an unknown email address, the answer is a made-up tenant, and the sign-in
there fails with the normal error. All tenants select it with the same key and
the same ordered list of tenants, so every tenant gives the same answer for one
address. The lookup does the same work for a known and an unknown address.

This makes a guess less certain. It does not hide accounts completely:

| Limit | Example |
| --- | --- |
| A made-up tenant can be unlikely for the person | A person is known to live in India, and the answer is `deu`. The person probably has no account. |
| Only real answers change when a country migrates | The answer changes from `deu` to `fra`, so the account exists |
| Made-up answers can change when a tenant is added | An answer that does not change is more likely to be real |
| An answer can change after a signup | A person who repeats the lookup over weeks can see it |

A mistyped address also sends the password to the made-up tenant. Every tenant
is operated by Vetchium, and no tenant stores or logs a password that fails.

The lookup needs a rate limit for each network address. No rate limit exists
today.

### When the directory is down

When no tenant can reach the directory, the lookup fails in the same way for
every address. The page then asks for the data country, and for the location
when the country has several tenants. The country table gives the tenant.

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
| Sign-in and forgot password | Continue. The page asks for the data country (section 6). |
| Opening search | Continues. It does not use the directory. |
| Signup, a new handle or alias, an email change, an Org domain change | Stops |

### Tenant database

| Change | Reason |
| --- | --- |
| Add `country_shard_id` to 111 of the 133 tables | All rows of a country can be found and copied |
| Put `country_shard_id` last in the primary key, and in foreign keys between these tables | PostgreSQL can filter a live copy only by [replica identity columns](https://www.postgresql.org/docs/19/logical-replication-row-filter.html). A child row always has the number of its parent. |
| Replace the stored tenant ID of another user with `country_shard_id`, in nine tables | Rows in other tenants stay correct after a migration |
| In federation tables and message payloads, replace the tenant of the source, of the destination, and of any other account with `country_shard_id` | A message that is sent again after a migration comes from another tenant, but from the same number |
| Replace three `bigint` identity columns with UUIDv7 | Two tenants can create the same `bigint` |

The 133 tables:

| Tables | Count | `country_shard_id` |
| --- | ---: | --- |
| `hub_users`, `orgs`, and the tables that reference them, directly or through another table | 93 | Yes |
| Shared ledgers, outboxes, signup tables, count deltas, `audit_events`, and `org_conversations` | 18 | Yes |
| Admin accounts, plans, permissions, tag catalogs, and signup domain lists | 20 | No. They belong to the tenant. |
| `country_shards` and `account_country_shards` | 2 | No. They copy the directory. |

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
- Two shared ledgers, `idempotency_ledger` and `audit_events`, also hold rows
  that belong to no account. Examples are an admin's idempotency record, and the
  record of a password reset for an unknown email address. Those rows use the
  number 0. A migration never copies them. A constraint refuses 0 in all other
  tables.
- An audit event about an account uses the number of that account, also when an
  admin did the action.
- `audit_events.tenant_id` records where the event occurred, and a migration
  does not change it. The Admin audit list must not filter on it, or the new
  tenant does not show the copied events.

### Writes name their `country_shard`

- Each write transaction on account data names one `country_shard`. The column
  `country_shard_id` takes its default value from it.
- The database refuses a row with a different number, and an account row without
  a number. This finds code that writes to the wrong country.
- The two ledgers that accept 0 are the exception. One transaction can write an
  admin's idempotency record with 0 and the audit event of an account with 102.
- A request that matches no account names 0. It must give the same answer as a
  request for a known account, for example `202` for a password reset.
- A worker job uses one transaction for each `country_shard`.

### Encryption

- TOTP secrets and stored payloads use one random key for each `country_shard`.
  The tenant's root key encrypts that key.
- Rows with 0 and the secrets of admins use a key of the tenant, as today.
- Today `DeriveKey` in `backend/internal/credentials` includes the tenant ID.
  Another tenant cannot read the secrets that it encrypts.

### Files

- The database has one row for each file, in `hub_profile_picture_objects`,
  `org_logo_objects`, and `org_offer_letter_objects`. These rows have
  `country_shard_id`, so the database lists the files of a country.
- Object keys stay opaque and unchanged. A number in the key would show the
  `country_shard` in every signed link.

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

## 9. Opening search

An Opening is stored in the tenant of its Org. Its work country can be any
country. For example, Infosys has the data country India and publishes
"Engineer, Berlin office". The Opening is in `ind1`, with the work country
Germany. A search for work in Germany must therefore ask every tenant.

```mermaid
sequenceDiagram
  participant P as Paul's browser
  participant D as Home tenant deu
  participant I as Tenant ind1
  participant U as Tenant usa1
  P->>D: Openings with work country Germany
  D->>D: Search the own database
  par Ask the other tenants together
    D->>I: Same filters
    I-->>D: Infosys, Berlin office
  and
    D->>U: Same filters
    U-->>D: Its first page
  end
  D->>D: Keep each answer for 5 minutes, then merge
  D-->>P: One page, newest first
  P->>D: Open or apply to the Infosys Opening
  D->>I: Read or apply
```

### Rules of the search

- The user selects work countries and other filters, and never a tenant. The
  filter for a work country also finds remote Openings that accept that country
  or accept the whole world, as today (OPN-SRCH-004).
- The home tenant searches its own database and asks all other tenants at the
  same time. It waits at most 2 seconds. `backend/internal/fanout` does this for
  other reads today.
- When a tenant does not answer, the page shows the other results and names the
  location of the missing tenant, for example "Germany" or "US West". It says
  that Openings of other countries can be missing too.
- Each tenant returns results in the same order (OPN-SRCH-005). Each result
  between tenants also carries its sort values: publication time, number of
  matching tags, and match rank. The home tenant needs them to merge and to make
  the position of each tenant.
- All tenants sort text with `COLLATE "C"`. The two search queries do not do
  this today.
- The match rank uses only the one Opening and the
  search text, so ranks of different tenants can be compared.
- The merged list removes a second copy of the same Org domain and Opening
  number, and moves the positions of both tenants past it. A copy can appear for
  a short time after a country migrates.
- The page key holds one position for each tenant. A tenant that did not answer
  keeps its position. The next page asks it again when its pause is over. Its
  results can then be newer than results on an earlier page.
- The list ends when every tenant that answers has no more results. For a
  missing tenant, the page offers "Try again".
- After a tenant did not answer, it has a pause of 30 seconds. During the pause,
  no search and no next page asks it. The home tenant uses a cached answer if it
  has one. Otherwise the page shows the tenant as missing. Only "Try again"
  ignores the pause. One slow tenant then does not make every search slow.
- The request to another tenant holds the filters and, for best match, the
  ideal-job text. It never holds the user's identity.
- The suggestions of Org names in the search form work in the same way.

### Cache

The home tenant keeps the answers of other tenants in the memory of each API
server for 5 minutes. This time is a starting value.

| Request | Cached | Reason |
| --- | --- | --- |
| Country and other fixed filters | Yes | Many users make the same search |
| Keyword, or Org name suggestions | No | Few users type the same words |
| Best match for the user's ideal job | No | The request contains the user's own text |
| The home tenant's own Openings | No | They are in the local database |
| An error or a missing answer | No | It is not an answer. The pause of 30 seconds decides when to ask again. |

- The cache key is the tenant, all filters, the order, the position, and the
  page size. A cached answer contains no user data.
- The cache has a maximum size and removes the oldest answers first.
- A signed link to a logo must be valid for longer than the cache time.
- An Opening that closed in the last 5 minutes can still be in the list. The
  Opening page always asks the Org's tenant and shows that the Opening is
  closed. The Org's tenant refuses an application.

### Best match for the user's ideal job

This search sends the ideal-job text to every tenant, without the user's name or
account. Today it goes only to the one tenant that the user selects. The page
must say this next to the control. The receiving tenant does not store or log
the text, as today (OPN-SRCH-014).

Hub Home shows three best matches without a choice by the user (PROF-JOB-006).
Home continues to search only the home tenant, so it sends no text to others.

## 10. What a later migration needs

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
| Files that cannot be listed by country | `country_shard_id` in the row of each file |
| A data country that changes with a profile edit | A separate field |
| A message that fixes the tenant when it is created | The tenant is found at each attempt |
| A receipt that remembers the tenant of the sender | It remembers the `country_shard` of the sender |
| An event for several countries, which can later be in different tenants | One destination `country_shard` for each event |
| A user who must know the tenant at sign-in | Sign-in looks up the tenant each time |

A migration can add these items later, without a change to stored rows:

- the procedure between the admins of both tenants;
- the copy tool, the comparison of row counts and checksums, and a way to stop
  writes and hide a `country_shard` in one tenant;
- the answer to a browser or an email link that still uses the old country
  table;
- the rules for sessions, for old backups, and for the deletion of the old copy.

The migration document must also decide what "all data of a country" means. Some
data about a French person belongs to somebody else. For example, an
application to an Indian Org belongs to that Org and is stored in India.

## 11. Costs and limits

| Cost or limit | Response |
| --- | --- |
| 111 tables and their foreign keys change | Do it before launch, while all data is disposable |
| 307 of 688 queries insert rows and need a number | Use the column default |
| Each write has one more check | Measure it in the profiling environment |
| A post with followers in 30 countries of `deu` sends 30 events to `deu`, not one | One relay call carries a batch of events. Measure it in the profiling environment. |
| An Opening search without a cached answer is as slow as the slowest tenant, up to 2 seconds | Measure it between real locations. The 30-second pause limits the effect of a tenant that is down. |
| The sign-in lookup can help a person guess who has an account | Section 6 lists the limits. Today sign-in shows nothing. |
| Each uncached Opening search runs in every tenant | The load grows with the number of tenants. Section 12 gives the next step. |
| A tenant becomes full | Stop signups in it early, and send new users to another tenant of the country. Existing accounts stay, and their data still grows. |
| Half of a `country_shard` cannot move | Each moved account needs a new number, and other tenants store the old one. Not in this design. |
| Two tenants of one country cannot become one tenant | The tenant would hold two numbers for the country, against rule 3. The rule is one constraint in the directory, so a later project can remove it. |
| A user cannot change the data country or the location | It needs a migration of one account. Not in this design. |
| A country splits, for example the United Kingdom | The accounts must go to new numbers one at a time. Not in this design. |

## 12. Alternatives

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

### How a search finds the Openings of other tenants

| Option | Why not now |
| --- | --- |
| Public copies of Openings in PostgreSQL tables of every tenant, updated by events | Searches are fast and local, but it needs new events, handlers, and a first full copy. Public data leaves the Org's country permanently. |
| PostgreSQL replication of those tables | Each tenant gets a login to the databases of the others. PostgreSQL has [no privileges on publications](https://www.postgresql.org/docs/19/logical-replication-security.html), so one wrong setting can expose private rows. |
| One SQLite file for each tenant, copied with Litestream | It exposes no private data. It adds a second database type, a shared store, and a second version of the text search. |
| Files on the CDN | A CDN cannot search, and anyone can read its files. Only signed-in users can see Openings today. |

Use the first option later if the search is too slow for users, or if about ten
tenants make the load too high. The search screen and its API stay the same.

## 13. Build order

All steps are before launch.

| Step | Work | Done when |
| --- | --- | --- |
| 1 | `country_shards` in the directory, and a copy in each tenant | The directory refuses a second number for a country in a tenant. A tenant restarts with its copy while the directory is down. |
| 2 | `country_shard_id`, new keys, and encryption keys. Writes name their number. Each signup request carries the data country from its first step. Worker jobs use one transaction for each `country_shard`. A new post sends one event to each `country_shard` that has followers. | All tests pass with two countries in each tenant. A write of an account row without a number fails. A tenant refuses a signup for a country that it does not hold. |
| 3 | The signup pages select the tenant from the primary country, and sign-in looks up the tenant | No signup, sign-in, or forgot-password screen asks for a tenant. An unknown address gets the same type of answer as a known one, from every tenant. The lookup has a rate limit. A suspended Org can sign in. Sign-in works while the directory is down. |
| 4 | All other commands and events use `country_shard` numbers | Mesh tests pass with an old copy of `country_shards`, with the directory down, and with a repeated message from another tenant that now holds the number |
| 5 | One number for each transaction | The database refuses a second number in a transaction, and a row with a number that the transaction did not name. The exception is 0 in the two ledgers. |
| 6 | Opening search asks every tenant, with the cache | A search finds an Opening of every tenant, and shows a notice when one tenant is down |
| 7 | CI test: copy the rows and files of one country to an empty tenant, then compare | Everything of that country arrives, and nothing of another country |

Until step 4, one transaction can still handle a command or an event between two
local accounts, as today. It names the number of each account before it writes
that account's rows. Step 5 ends this.

Step 7 is the proof of R4. It is a test, not a migration tool.

Step 6 does not depend on steps 1 to 5.

### Rules that the build changes

These rules in `agent-guides/` contradict this design. Each step changes its own
rules.

| Guide | Rules | What they say today |
| --- | --- | --- |
| `hub-signup.md` | GU-SIG-001, Region selection | No answer at sign-in shows another home tenant. The lookup makes this protection weaker (section 6). |
| `hub-signup.md` | Signup ownership, GU-SIG-003, GU-SIG-005 | Links, emails, and problems name the tenant |
| `orgs.md` | Home tenant and admission, Signup | Signup lists tenants, accepts every country, and asks for the country at completion |
| `orgs.md` | Sign-in and account security, Portal | No global lookup of the domain, and a region picker at sign-in |
| `orgs.md` | Domain re-verification | A release frees the domain. No rule lets sign-in still find it. |
| `ui.md` | Global portals and regions | The user selects a region before sign-in, and personal data goes only there |
| `backend.md` | Emailed links and problems | They name a region by tenant ID |
| `glossary.md` | Migration, Org country, Signup region | A migration moves one account. The Org country does not decide the tenant. |
| `federation.md` | GU-DIR-001 | The email lookup finds no address of an unfinished email change |
| `federation.md` | Rules for commands, events, cached routes, reads, and migration | They use the home tenant of each account. The browser talks only to its home tenant. A tenant does not keep a directory answer. |
| `posts.md` | PST-TL-003, PST-TL-009 | One event for each post and tenant |
| `posts.md` | PST-REL-001, PST-REL-015, PST-FOL-002, PST-TL-004, PST-RPT-009, PST-RPT-010 | They store or send a tenant ID |
| `posts.md` | PST-RPL-014 | The delta table has no key |
| `openings.md` | OPN-SRCH-001, 002, 005 to 010, 013, and 014 | One region for each search, with a region picker. No partial or cached answers, and no stored query. |
| `openings.md` | OPN-GEN-001 | No other tenant keeps a copy of an Opening. The cache holds search results for 5 minutes. |

## 14. Decisions to confirm

| # | Question | Used in this document |
| --- | --- | --- |
| 1 | Can "best match" send the ideal-job text to every tenant? | Yes, with a notice next to the control. The alternative is to search only the home tenant. |
| 2 | Is it acceptable that the sign-in lookup can help a person guess who has a Hub account? | Yes. The alternative sends the password through the first tenant to the home tenant, and then shows nothing. |

## 15. Tested and not tested

A test on 2026-12-22 copied the rows of one shard number between two PostgreSQL
19.0 containers on one laptop, while eight clients wrote.

| Check | Result |
| --- | --- |
| Size | 200 users, 200,000 Timeline rows, about 19,000 posts |
| Counts and checksums of the five copied tables | Identical |
| Rows of another number in the new database | 0 |

The test shows that PostgreSQL can copy rows by one number while users work.
Not tested: files, encryption keys, and a country of real size.

A test on 2026-12-27 measured the check on each write, as the application role on
PostgreSQL 19.0 on one laptop, with 100 transactions of each kind
(`TestCountryShardTriggerCost`). Each transaction also wrote one audit event.
The times are medians.

| Transaction | Without the triggers | With the triggers |
| --- | ---: | ---: |
| Insert 10,000 Timeline rows and commit | 151.6 ms | 153.5 ms |
| Insert one Timeline row and commit | 1.11 ms | 1.12 ms |

The difference is within the noise of the test. A row with the correct number
starts no function: the condition of the trigger is all that runs.

A run on 2026-12-27 put load on four tenants on one laptop, without network
latency. It is not a sizing. [`query-locking.md`](../query-locking.md) section 5
has the machine, the data, and the figures.

| Path | Median | p95 |
| --- | ---: | ---: |
| Sign-in lookup | 10.1 ms | 15.7 ms |
| Opening search, other tenants' answers from the cache | 4.6 ms | 14.3 ms |
| Opening search, no cache, four tenants | 18.6 ms | 33.4 ms |
| Follow between two numbers of one tenant (same number: 14.5 ms) | 15.5 ms | 25.0 ms |

Not measured:

- The smallest sizing, and so any capacity figure. It needs three Linux hosts
  reachable by SSH and published images of the build.
- Opening search between real locations.
- Events between tenants for one post, when followers are in many countries.
