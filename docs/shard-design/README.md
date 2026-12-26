# Data country and country moves

Status: design of 2026-12-26. Nothing in this document is built. It replaces
the shard proposal of 2026-12-22.

## 1. Requirements

| # | Requirement |
| --- | --- |
| R1 | At signup, the user selects a **data country**. The user never selects a region. |
| R2 | Vetchium maps each data country to one region. |
| R3 | A Vetchium admin can move a country to another region, for example France to a new region in France. |
| R4 | Only an admin starts a move. No limit and no job starts one. |
| R5 | A move can follow a policy decision. France or the United Kingdom can require its data to be in its own country. |
| R6 | Users of other countries continue to work during a move. |

## 2. The design in short

- One table maps each country to a region: France → `deu`.
- Each country's data is in its own **shards**. A shard never mixes two
  countries.
- To move France, Vetchium copies France's shards to the new region while
  users work. It then changes one row in the table: France → `fra`.
- All of France switches at the same moment.

## 3. Words

| Word | Meaning |
| --- | --- |
| Data country | The country that the user selects at signup. It decides where the account's data is. |
| Region | A hosting location with its own PostgreSQL, SeaweedFS, APIs, and workers. The code calls it a tenant. |
| Shard | A numbered group of accounts of one data country |
| Directory | The global database of `global-coordinator`. It finds accounts. |
| Admin | A Vetchium operator who runs the move tool |

```mermaid
flowchart TB
  subgraph dir["Directory"]
    map["Country table<br/>Germany: deu<br/>France: deu<br/>India: ind1"]
  end
  subgraph deu["Region deu"]
    subgraph dbd["PostgreSQL"]
      s1["Shard 101<br/>Germany"]
      s2["Shard 102<br/>France"]
    end
    f1["SeaweedFS<br/>files of shards 101 and 102"]
    b1["Backups"]
  end
  subgraph ind1["Region ind1"]
    subgraph dbi["PostgreSQL"]
      s3["Shard 201<br/>India"]
      s4["Shard 202<br/>India"]
    end
    f2["SeaweedFS<br/>files of shards 201 and 202"]
    b2["Backups"]
  end
  map --> deu
  map --> ind1
  dbd --> b1
  f1 --> b1
  dbi --> b2
  f2 --> b2
```

## 4. Rules

1. Each country is in exactly one region. One region can hold many countries.
2. Every country has a row in the country table. A country without its own
   region uses the region that the admin selected for it.
3. A small country has one shard. A large country has many shards, all in the
   same region.
4. A shard number is permanent and is never used again.
5. The data country does not change when a user edits the profile. It is a
   separate field from `resident_country`.
6. A new shard opens when the current one has 1 million accounts. This number
   is a starting value.

Why shards, and not only a country code in each row:

- A country can be too large for one database. India can then use several
  databases in `ind1`, with different shards in each.
- Countries split and merge. Only the table that names a shard's country
  changes in a merge.

## 5. What users see

| Screen | Today | New |
| --- | --- | --- |
| Hub signup | The user selects a country and a region | The user selects the data country only |
| Org signup | The person selects a region | The person selects the Org's data country only |
| Sign-in, Hub and Orgs | The user selects a region | The user selects the data country. The portal finds the region. |
| Email links | The link names the region | The link names the data country |

- The signup page tells the user that this choice decides where the data is
  stored, and that a profile edit does not change it.
- A wrong data country at sign-in gives the same answer as a wrong password.
  This is true even when both countries are in one region. The answer never
  tells anybody where an account is.

### A browser with an old country table

Each portal has the country table built in. A browser tab can stay open during
a move and send a French sign-in to `deu`.

- Each sign-in and signup request carries the data country.
- A region that does not hold that country answers `data-country-moved` with
  the correct region. The portal sends the request there.
- The answer depends on the country only, never on the account.

## 6. Data model

### Directory

| Table | Columns | Rows |
| --- | --- | --- |
| Countries | country, region | One for each country |
| Shards | shard number, country, database | One for each shard |
| Accounts | account ID, shard number, handle or domains, keyed email hash | One for each account |

- The accounts table stores the shard number in place of `home_tenant_id`. A
  move of France changes no account row.
- Every service keeps the first two tables in memory. They are small.

### Region database

| Change | Reason |
| --- | --- |
| Add `data_country` and `shard_id` to `hub_users` and `orgs` | They record the owner's country and shard |
| Add `shard_id` to the other tables that a Hub user or an Org owns, and to the shared ledgers. The total is 109 tables. | The copy selects France's rows by this column |
| Put `shard_id` last in the primary key and in foreign keys between these tables | PostgreSQL can filter a live copy only by [replica identity columns](https://www.postgresql.org/docs/19/logical-replication-row-filter.html). A child row also cannot be in another shard than its parent. |
| Replace the stored tenant ID of another user with the shard number, in nine tables | Other regions then change nothing when France moves |
| Replace three `bigint` identity keys with UUIDv7 | Two databases can create the same `bigint` |
| Encrypt TOTP secrets and stored payloads with one key for each shard | Today the key contains the tenant ID, so a copied secret is unreadable in `fra` |

- The nine tables are `hub_relationships`, `hub_relationship_copies`,
  `hub_timeline_entries`, `hub_user_mutes`, `hub_posts`, `hub_post_quotes`,
  `hub_post_repeats`, `hub_reply_texts`, and `hub_post_replies`.
- The three keys are in `hub_follow_log`, `hub_post_count_deltas`, and
  `hub_user_count_deltas`.
- Each shard key is random. The region's root key encrypts it. A move encrypts
  the shard key again for the new region, and no row changes.
- Admin accounts belong to the region. They do not move.

### Writes name their shard

Each write transaction names the shards that it changes. The database refuses:

- a write to a shard that the transaction did not name;
- a write to a shard that is not active in this database.

The move tool uses the second rule to stop writes. The first rule finds code
that forgets to name a shard.

### Reads skip inactive shards

During a move, one database holds a copy that it must not show. Each search,
each lookup by handle, email, or domain, and each worker job must skip a shard
that is not active in its database.

### Files

- Each object key starts with the shard number, so the tool can list France's
  files.
- Object IDs do not change in a move.

## 7. Moving a country

### Before the move

The admin prepares these items. The tool checks them and refuses to start if
one is missing.

- The new region runs, with a standby database and a tested backup.
- Both portals and all regions know the new region. The country table still
  says France → `deu`.
- Both databases have the same schema version. No schema change runs during
  the move.
- The new region offers every plan that French accounts have.
- Users in France got an email that gives the date and tells them to sign in
  again.

### Steps

| # | Who | Step | Effect on users in France |
| --- | --- | --- | --- |
| 1 | Admin | Starts the move: France, `deu` to `fra` | None |
| 2 | Tool | Copies the rows and files, then sends each new change | None |
| 3 | Tool | Compares both copies and reports the result | None |
| 4 | Admin | Confirms the switch | None |
| 5 | Tool | Stops signups, writes, and worker jobs for France in `deu` | They can read. They cannot write. |
| 6 | Tool | Copies the last changes and compares the row counts | The same |
| 7 | Tool | Changes the directory in one transaction: France → `fra` | The same |
| 8 | Tool | Makes France's shards active in `fra` and inactive in `deu` | They sign in again and select France, as before |
| 9 | Admin | Confirms the deletion | None |
| 10 | Tool | Deletes France's rows, files, and shard keys from `deu` | None |

```mermaid
sequenceDiagram
  participant A as Admin
  participant T as Move tool
  participant O as Region deu
  participant N as Region fra
  participant D as Directory
  A->>T: Move France from deu to fra
  O->>N: Copy rows and files, then each change
  T->>A: Both copies are equal
  A->>T: Switch
  T->>O: Stop writes for France
  O->>N: Send the last changes
  T->>D: France is in fra
  T->>N: Make France active
  T->>O: Make France inactive
  A->>T: Delete the old copy
  T->>O: Delete France's data
```

- All shards of France switch together. Sign-in finds the region from the
  country, so half of a country cannot be in another region.
- Sessions are not copied. Every user in France signs in again.
- In steps 5 to 8, a user of another country who acts on a French account, for
  example by a follow, gets a "try again" answer. All their other work
  continues.
- A pending signup in France that is not complete at step 5 must start again.
- Every admin step writes an audit event with the admin's name. Steps 4 and 9
  require the admin to type the country name.

### When something fails

| Moment | Result |
| --- | --- |
| Before step 7 | The admin cancels, or the tool does. `deu` accepts writes again, and the tool deletes the copy in `fra`. No data is lost. |
| Steps 5 and 6 take more than 5 minutes | The tool cancels the switch. The admin tries again later. Five minutes is a starting value. |
| After step 7 | The tool continues forward until step 8 is complete. It never goes back, because `fra` can have new writes. |
| The admin wants France back in `deu` | Run a new move from `fra` to `deu` |

### Messages during the move

- **Commands**, such as a job application, have an ID. The ledgers move with
  the shard. A repeated command finds its stored answer in `fra`.
- **Events** find the region of the destination shard at each attempt. An
  event that waits during the switch then goes to `fra`.
- **A new post** sends one event to each region that has followers. The event
  lists the follower shards. A region refuses the shards that it does not
  hold, and the sender sends those to the correct region.
- **An old country table** in another service gives the answer `421
  federation-authority-misdirected`, which exists today. The service loads the
  new table and tries again.

## 8. What a move does not cover

A policy can say "all data of our people". This table shows what France gets.

| Data | Moves to `fra`? | Reason |
| --- | --- | --- |
| French users: profile, posts, reply texts, Timeline, settings, files | Yes | They own it |
| French Orgs: Openings, applications, interviews, offers, contacts, files | Yes | They own it. It includes applications from people of other countries. |
| Audit events and ledgers of these accounts | Yes | They have the shard number |
| A French user's application to an Org of another country | No | The Org owns it |
| A copy of a French user's reply under a post from another country | No | The post's author owns the list of replies |
| Messages between a French user and an agency of another country | No | The agency owns the conversation |
| Handle, account ID, Org domains, and keyed email hash | No | The directory must keep them unique for the whole world |
| Backups of `deu` made before the deletion | No | They contain France until they expire |

- The move is complete for a policy only when the old backups are gone. The
  backup retention period sets that date.
- The application form must tell a French user that an Org of another country
  stores the application in its own region.

## 9. Backups and standbys

- Each region has standby databases in the same region. A commit waits for one
  of them.
- Backups stay under the same law as the region, at a second site.
- One backup contains the full region, with all its countries. To restore one
  country, restore the backup to a temporary database and copy its shards.
- Back up PostgreSQL, SeaweedFS, and the secrets from the same point in time.

## 10. Costs and risks

| Cost or risk | Response |
| --- | --- |
| 109 tables and their foreign keys change | Do it before launch, while all data is disposable |
| 307 of 688 queries insert rows and need a shard number | Take the column default from the shard that the transaction names |
| A read can forget to skip an inactive shard, and show old French data in `deu` | A CI test moves a country and then calls every read route in the old region |
| Each write has one more check | Measure it in the profiling environment |
| The move tool connects to two databases in different regions | Create its database roles for one move, and delete them after it |
| `deu` keeps changes on disk until `fra` reads them | The tool shows the disk use. The admin can cancel. |
| A user cannot change the data country | Not in this design. It needs a tool that moves one account. |
| A country splits, for example the United Kingdom | The accounts must move to new shards one at a time. Not in this design. |

## 11. Alternatives

| Option | Why not |
| --- | --- |
| The user selects the region | It breaks R1. One country is then in several regions. |
| Move a country automatically at a limit | It breaks R4 |
| Move one shard of a country at a time | Sign-in finds the region from the country. The country must switch at once. |
| One database for each country | About 250 databases, and most are almost empty. Each one needs upgrades, backups, and connections. |
| Stop France, copy, and start again | Simple, but users cannot work during the full copy. A large country can take hours. |

## 12. Build order

| Step | When | Work | Done when |
| --- | --- | --- | --- |
| 1 | Before launch | Country table. Signup and sign-in use the data country. | No screen shows a region choice for signup or sign-in |
| 2 | Before launch | Shard numbers, new keys, shard keys, and object key prefixes | All tests pass with two countries in each region |
| 3 | Before launch | Write and read rules of section 6 | A write without a named shard fails in every test |
| 4 | Before launch | Standbys and tested backups | A failure of the primary loses no committed data |
| 5 | Before launch | CI test: copy one country to an empty database and compare | Every row and file of the country arrives, and no other row |
| 6 | Before the first country move | The move tool of section 7 | A test move works under load, and a cancel works at each step before 7 |

Steps 1 to 3 change schemas and contracts. After launch, they need a migration
of live data.

## 13. Decisions to confirm

| # | Question | Used in this document |
| --- | --- | --- |
| 1 | Does an Org also select a data country? | Yes, with the same rules |
| 2 | Can the data country differ from the country where the person lives? | Yes. The user selects it. |
| 3 | Do applications to Orgs of other countries stay there after a policy move? | Yes. Get legal advice before the first policy move. |
| 4 | How long does `deu` keep France's data after the switch? | Until the admin confirms the deletion |
| 5 | How long are backups kept? | Not decided. It sets when a policy move is complete. |

## 14. Tested and not tested

A test on 2026-12-22 moved one shard between two PostgreSQL 19.0 containers on
one laptop, while eight clients wrote.

| Check | Result |
| --- | --- |
| Size | 200 users, 200,000 Timeline rows, about 19,000 posts |
| First copy and catch-up | 1.9 s |
| Writes stopped | 127 ms |
| Counts and checksums of the five tables | Identical |
| Rows of the other shard in the new database | 0 |

Not tested:

- A move between real regions, with files, workers, and the directory.
- A country with several shards that switch together.
- The time that writes stop for a real country.
- The cost of the shard check on each write.
- A failure in the middle of a move.
