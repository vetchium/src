# Data country and shards

Status: design of 2026-12-26. Nothing in this document is built. It replaces
the shard proposal of 2026-12-22.

## 1. Requirements

| # | Requirement |
| --- | --- |
| R1 | At signup, the user selects a **data country**. The user does not select a shard. |
| R2 | Vetchium maps the data country to a tenant. |
| R3 | One tenant can hold several countries. |
| R4 | A later project can migrate a country to another tenant, for example France to a new tenant in France. No choice in this design prevents that migration. |

**Out of scope:** the migration itself. Each tenant has its own admins, so a
migration needs the admins of two tenants to work together. A separate document
must define that procedure and its tools.

## 2. The design in short

- A table maps each data country to a tenant: France → `deu`.
- Each account belongs to one **shard**. A shard holds accounts of one data
  country only.
- Each row that belongs to an account stores the shard number.
- Other tenants refer to an account by its shard number, not by its tenant.
- Only the directory records which tenant holds a shard.

A migration can then copy a country's rows by shard number, and change the
tenant of those shards in one place.

## 3. Words

| Word | Meaning |
| --- | --- |
| Data country | The country that the user selects at signup for the storage of their data |
| Tenant | One isolated installation in one location: PostgreSQL, SeaweedFS, APIs, workers, and Admin portal. Examples: `deu`, `ind1`, `sgp`, `usa1`. |
| Shard | A numbered group of accounts in one tenant, all with the same data country |
| Directory | The global database of `global-coordinator`. It finds accounts. |

```mermaid
flowchart TB
  subgraph dir["Directory"]
    map["Shard 101: Germany, in deu<br/>Shard 102: France, in deu<br/>Shard 201: India, in ind1<br/>Shard 202: India, in ind1"]
  end
  subgraph deu["Tenant deu"]
    dbd[("PostgreSQL<br/>shard 101: Germany<br/>shard 102: France")]
    f1[("SeaweedFS<br/>files of shards 101 and 102")]
  end
  subgraph ind1["Tenant ind1"]
    dbi[("PostgreSQL<br/>shards 201 and 202: India")]
    f2[("SeaweedFS<br/>files of shards 201 and 202")]
  end
  map --> dbd
  map --> dbi
```

## 4. Rules

1. Every country has at least one tenant in the country table.
2. A shard holds one data country and is in one tenant.
3. A small country has one shard. A large country has many shards.
4. A shard number is permanent and is never used again.
5. The tenant selects the shard at signup. It uses the open shard of that
   country.
6. A new shard opens when the current one has 1 million accounts. This number
   is a starting value.
7. The data country is a separate field from `resident_country`. A profile edit
   does not change it.

## 5. The user does not select a shard

A shard is not a location. All shards of a tenant use the same servers in the
same place, so no shard is faster for a user.

US East, US Central, and US West are three locations. Each one needs its own
servers, so each one is a **tenant**, for example `usa1`, `usa2`, and `usa3`.
The useful question is whether a user can select the tenant.

| Case | What the user selects |
| --- | --- |
| The country has one tenant. This is true for every country today. | The data country only |
| The country has several tenants, later | The data country, then the location: US East, US Central, or US West |

The design permits the second case, because each shard records its own tenant.
Two shards of the United States can be in two tenants.

Do not add several tenants for one country only to increase speed. The choice
has these costs:

| Cost | Reason |
| --- | --- |
| One more question at signup and at sign-in | The portal must know the tenant before it sends the password. The browser can remember the last choice. |
| A wrong choice stays | A person who moves from New York to California needs an account migration |
| More work between tenants | A follow or an application between US East and US West goes through the mesh |
| Uneven load | Most users can select the same location |
| More operations | Each tenant has its own database, backups, admins, and upgrades |

Add a second tenant for a country when one tenant cannot hold it, or when a
measurement shows that distance makes pages too slow.

## 6. Signup and sign-in

| Screen | Today | New |
| --- | --- | --- |
| Hub signup | The user selects a country and a tenant | The user selects the data country |
| Org signup | The person selects a tenant | The person selects the Org's data country |
| Sign-in, Hub and Orgs | The user selects a tenant | The user selects the data country. The portal finds the tenant. |
| Email links | The link names the tenant | The link names the data country |

- When a country has several tenants, these screens also ask for the location,
  and email links also name the tenant.
- The signup page tells the user that the data country decides where the data
  is stored, and that a profile edit does not change it.
- Each signup and sign-in request carries the data country. A tenant refuses a
  signup for a country that it does not serve.
- A wrong data country at sign-in gives the same answer as a wrong password.
  This is true even when one tenant holds both countries. Each user then signs
  in with the correct country, and sign-in also works after a migration.
- The country table is deployment configuration, as the signup table is today.
  An admin of one tenant cannot change it.

## 7. Data model

### Directory

| Table | Columns | Rows |
| --- | --- | --- |
| Shards | shard number, data country, tenant, version | One for each shard |
| Accounts | account ID, shard number, handle or domains, keyed email hash | One for each account |

- The accounts table stores the shard number in place of `home_tenant_id`.
- Every service keeps the shards table in memory. It is small.
- The version increases when the tenant of a shard changes. A service with an
  old version loads the table again.

### Tenant database

| Change | Reason |
| --- | --- |
| Add `data_country` and `shard_id` to `hub_users` and `orgs` | They record the account's country and shard |
| Add `shard_id` to every other table that a Hub user or an Org owns, and to the shared ledgers. The total is 109 tables. | All rows of a country can be found and copied |
| Put `shard_id` last in the primary key, and in foreign keys between these tables | PostgreSQL can filter a live copy only by [replica identity columns](https://www.postgresql.org/docs/19/logical-replication-row-filter.html). A child row is always in the shard of its parent. |
| Replace the stored tenant ID of another user with the shard number, in nine tables | Rows in other tenants stay correct after a migration |
| Replace three `bigint` identity keys with UUIDv7 | Two tenants can create the same `bigint` |

- The nine tables are `hub_relationships`, `hub_relationship_copies`,
  `hub_timeline_entries`, `hub_user_mutes`, `hub_posts`, `hub_post_quotes`,
  `hub_post_repeats`, `hub_reply_texts`, and `hub_post_replies`.
- The three keys are in `hub_follow_log`, `hub_post_count_deltas`, and
  `hub_user_count_deltas`.
- Admin accounts belong to the tenant. They have no shard.

### Writes name their shard

- Each write transaction names the shards that it changes. `shard_id` takes its
  default value from the named shard.
- The database refuses a row of a shard that the transaction did not name. This
  finds code that writes to the wrong shard.

### Encryption

- TOTP secrets and stored payloads use one random key for each shard. The
  tenant's root key encrypts the shard key.
- Today `DeriveKey` in `backend/internal/credentials` includes the tenant ID.
  Another tenant cannot read the secrets that it encrypts.

### Files

- Each object key starts with the shard number, so the files of a country can
  be listed.
- Object IDs do not contain the tenant.

## 8. Messages between tenants

- A command or an event names the destination account or shard. The sender finds
  the tenant from the shards table at each attempt.
- A new post sends one event to each tenant that has followers. The event lists
  the follower shards.
- A tenant refuses a message for a shard that it does not hold. For commands,
  the answer `421 federation-authority-misdirected` exists today.
- Two accounts in the same tenant use the same commands and events as two
  accounts in different tenants.

## 9. What a later migration needs

This section is the check for R4. Each row names a choice that would break a
migration, and the choice in this design.

| A choice that breaks a migration | This design |
| --- | --- |
| A shard that mixes countries | One data country for each shard |
| Rows without an owner, such as `idempotency_ledger` today | `shard_id` in every owned table and ledger |
| A stored tenant ID for another user | A shard number |
| A number that two tenants can both create | UUIDv7 |
| A secret that only one tenant can read | One key for each shard |
| Files that cannot be listed by country | The shard number in the object key |
| A data country that changes with a profile edit | A separate field |
| A message that fixes the tenant when it is created | The tenant is found at each attempt |
| A user who must know the tenant | The user selects a country |

A migration can add these items later, without a change to stored rows:

- the procedure between the admins of both tenants;
- the copy tool, and a way to stop writes and hide a shard in one tenant;
- the answer to a browser that still has the old country table;
- the rules for sessions, old backups, and deletion.

The migration document must also decide what "all data of a country" means. Some
data about a French person belongs to somebody else. For example, an
application to an Indian Org belongs to that Org and is stored in `ind1`.

## 10. Costs

| Cost | Response |
| --- | --- |
| 109 tables and their foreign keys change | Do it before launch, while all data is disposable |
| 307 of 688 queries insert rows and need a shard number | Use the column default |
| Each write has one more check | Measure it in the profiling environment |
| A user cannot change the data country | It needs a migration of one account. Not in this design. |
| A country splits, for example the United Kingdom | The accounts must go to new shards one at a time. Not in this design. |

## 11. Alternatives

| Option | Why not |
| --- | --- |
| The user selects a shard | A shard is an internal number and gives no speed (section 5) |
| Store only the country code in each row | A large country could not be divided between two tenants. A merge of countries would change every row. |
| One tenant for each country | About 250 tenants, and most are almost empty. Each one needs servers, backups, admins, and upgrades. |
| Add `shard_id` when the first migration is planned | Every tenant would then change 109 tables with live data |

## 12. Build order

All steps are before launch.

| Step | Work | Done when |
| --- | --- | --- |
| 1 | Signup and sign-in use the data country | No signup or sign-in screen asks for a tenant |
| 2 | Shard numbers, new keys, shard keys, and object key prefixes | All tests pass with two countries in each tenant |
| 3 | Writes name their shard | A write without a named shard fails in every test |
| 4 | Commands and events use shard numbers | Mesh tests pass with an old shards table |
| 5 | CI test: copy the rows and files of one country to an empty tenant, then compare | Everything of that country arrives, and nothing of another country |

Step 5 is the proof of R4. It is a test, not a migration tool.

## 13. Decisions to confirm

| # | Question | Used in this document |
| --- | --- | --- |
| 1 | Does an Org also select a data country? | Yes, with the same rules |
| 2 | Can the data country differ from the country where the person lives? | Yes |
| 3 | When a country has several tenants, can the user select the location? | Yes. Until then, no screen asks. |

## 14. Tested and not tested

A test on 2026-12-22 copied one shard between two PostgreSQL 19.0 containers on
one laptop, while eight clients wrote.

| Check | Result |
| --- | --- |
| Size | 200 users, 200,000 Timeline rows, about 19,000 posts |
| Counts and checksums of the five tables | Identical |
| Rows of the other shard in the new database | 0 |

The test shows that PostgreSQL can copy one shard by its number while users
work. Not tested: files, shard keys, a shard of real size, and the cost of the
check on each write.
