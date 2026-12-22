# Shard design

Status: proposal of 2026-12-22. Nothing in this document is built.

## 1. Decision

Keep PostgreSQL and SeaweedFS. Keep the cross-region commands and events.
Change the unit of storage.

Today one tenant is one region, one database, and one routing address. The
proposal separates them:

- A **shard** is a numbered group of accounts with one country label.
- A **cell** is one PostgreSQL primary with its standbys. It holds many shards.
- A **region** is a hosting location. It has one or more cells.

To move a country, move its shards. No row in another region changes.

## 2. Goals

| Goal | How the design meets it |
| --- | --- |
| Hold billions of accounts | Add cells. No cell holds more than it can serve. |
| Move a country to its own region | Move the shards with that country's label (section 7) |
| Survive a country split or merge | Change labels, or move accounts between shards (section 6) |
| Keep the number of databases low | Count cells by data size, not by country (section 10) |
| Continue when a region is down | Each cell commits alone (section 9) |
| Use only free and open source software | PostgreSQL and SeaweedFS |

## 3. Problems today

A script classified all 688 tenant queries and all 131 tenant tables.

| Problem | Evidence |
| --- | --- |
| No code moves an account | The directory has `routing_version`, but no query changes `home_tenant_id` |
| A moved user's Timeline misses posts | Nine tables store a tenant ID for another user. PST-TL-003 in [`posts.md`](../../agent-guides/posts.md) records the problem. |
| A moved user's two-factor sign-in fails | `DeriveKey` in `backend/internal/credentials` includes the tenant ID |
| Shared ledgers have no owner column | Examples: `idempotency_ledger`, `federation_inbox`, `federation_outbox`, `audit_events` |
| One database limits each region | One `db` container serves each region, with no standby |
| Workers cannot scale out | The production runbook forbids a second `workers` replica |

The schema already has one property that this design needs. Only 2 of the 688
queries read both Hub and Org tables: `ListAdminAuditEvents` and
`IsLocalFederationPrincipal`.

## 4. Architecture

### Today

```mermaid
flowchart TB
  dir["Global directory<br/>account to tenant"]
  subgraph deu["Tenant deu: one region, one database"]
    dbd[("PostgreSQL<br/>Germany, France, Spain and others, mixed")]
  end
  subgraph ind1["Tenant ind1: one region, one database"]
    dbi[("PostgreSQL<br/>India")]
  end
  dir --- deu
  dir --- ind1
  deu <-->|"commands and events"| ind1
```

### Proposed

```mermaid
flowchart TB
  dir["Global directory<br/>account to shard<br/>shard to country and cell"]
  subgraph deu["Region deu"]
    subgraph d1["Cell deu-1"]
      s1["Shard 101<br/>DE users"]
      s2["Shard 102<br/>FR users"]
      s3["Shard 103<br/>DE Orgs"]
    end
    filesd[("SeaweedFS")]
  end
  subgraph ind1["Region ind1"]
    subgraph i1["Cell ind1-1"]
      s4["Shard 201<br/>IN users"]
      s5["Shard 202<br/>IN Orgs"]
    end
    subgraph i2["Cell ind1-2"]
      s6["Shard 203<br/>IN users"]
    end
    filesi[("SeaweedFS")]
  end
  dir --- deu
  dir --- ind1
  deu <-->|"commands and events"| ind1
```

A cell has its own database, API servers, and workers. The cells of a region
share one SeaweedFS cluster and one public host name.

### Shard rules

- A shard number is opaque and permanent. It is never reused.
- A shard holds Hub users or Orgs, never both.
- A shard has one country label and lives in one cell.
- One country can have shards in several regions, because a user can select a
  region at signup.
- A shard closes to new accounts at 1 million accounts or 200 GB, whichever
  comes first. Both numbers are starting values. Tune them after measurement.

### The country is a label

The country code is not a storage key, for three reasons:

- Countries split and merge. A key change rewrites every row.
- ISO has reused a code. `CS` meant Czechoslovakia, then
  [Serbia and Montenegro](https://datatracker.ietf.org/doc/statement-iab-2003-09-25-iso-cs-code/).
- A user can edit `resident_country` at any time. A profile edit must not move
  data.

An account's **data country** is the label of its shard. Signup sets it. Only
an account move changes it.

## 5. Data model

### Tables

| Class | Tables | Change |
| --- | --- | --- |
| Owned by a Hub user | 41 | Add `shard_id` |
| Owned by an Org | 57 | Add `shard_id` |
| Shared ledgers: audit, idempotency, commands, inbox, outbox, watermarks, email outboxes | 11 | Add `shard_id` |
| Signup requests, before an account exists | 2 | None |
| Admin accounts | 9 | None. They belong to the region. |
| Catalogs and domain lists | 11 | None. Every cell has a copy. |

### Keys

```sql
CREATE TABLE vetchium.hub_posts (
    post_id text COLLATE "C" NOT NULL,
    shard_id integer NOT NULL,
    author_hub_user_did uuid NOT NULL,
    -- other columns
    PRIMARY KEY (post_id, shard_id),
    FOREIGN KEY (author_hub_user_did, shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, shard_id)
);
```

- Put `shard_id` **last** in each primary key. Current queries then keep their
  index order.
- PostgreSQL needs `shard_id` in the key. A replication row filter can use
  only [columns of the replica identity](https://www.postgresql.org/docs/19/logical-replication-row-filter.html)
  when it publishes updates and deletes.
- Include `shard_id` in each foreign key between owned tables. A child row can
  then never be in a different shard from its parent.
- Replace the stored tenant ID of a remote user with a shard number. Nine
  tables change, for example `remote_tenant_id` becomes `remote_shard_id`.
- Replace the three `bigint` identity keys with UUIDv7. Two cells can create
  the same `bigint`. The tables are `hub_follow_log`,
  `hub_post_count_deltas`, and `hub_user_count_deltas`.

### Encryption keys

- Give each shard one random data key. Encrypt the shard's TOTP secrets and
  stored payloads with it.
- Wrap the data key with the region's root key.
- A move unwraps the data key at the source and wraps it for the destination.
  No ciphertext in a row changes.

## 6. Routing

### Two lookups

```mermaid
flowchart LR
  A["Handle, email digest,<br/>Org domain, or DID"] -->|"directory lookup"| S["Shard number"]
  S -->|"cached shard map"| C["Cell and region"]
  S -->|"cached shard map"| L["Country label"]
```

- The first lookup has one row for each account. The directory stores
  `shard_id` in place of `home_tenant_id`.
- The second lookup is the **shard map**. It has thousands of rows, so every
  service keeps a full copy in memory.
- Each shard map row has a version. A move increases it.
- Most messages between regions already carry the shard number. They need no
  directory call.

### Stale routes

A cell that does not hold a shard answers `421
federation-authority-misdirected`. This answer exists today. The caller
refreshes its shard map and sends the same command ID again.

### Requests inside a region

- With one cell in a region, routing does not change.
- With several cells, a small router reads the shard number from the session
  token and forwards the request to the cell.
- At sign-in there is no token. The region keeps its own index from email
  digest or Org domain to shard. Sign-in then works when the directory is down.

### When a country changes

| Event | Action | Data copied |
| --- | --- | --- |
| A country gets its own region | Move its shards | Only those shards |
| Countries merge | Change the labels | None, unless the law requires one location |
| A country splits, and each shard fits one new country | Change the labels | None, or only those shards |
| A country splits, and a shard has users of several new countries | Move accounts to new shards | Only those accounts |
| One user relocates | Move one account | One account |

```mermaid
flowchart LR
  subgraph before["Before"]
    subgraph b1["Region deu"]
      x1["Shard 101 DE"]
      x2["Shard 102 FR"]
      x3["Shard 104 FR"]
    end
  end
  subgraph after["After"]
    subgraph a1["Region deu"]
      y1["Shard 101 DE"]
    end
    subgraph a2["Region fra"]
      y2["Shard 102 FR"]
      y3["Shard 104 FR"]
    end
  end
  before ==>|"move shards 102 and 104, one at a time"| after
```

### Account moves cost more

An account move changes the account's shard number. Other regions hold the old
number, so the move has more steps than a shard move:

1. Copy the account's rows to the new shard with the new `shard_id`.
2. Block the account's writes, copy the last changes, and update the directory.
3. Keep a forwarding row in the old cell.
4. Send `hub-follow-set` again for each user that the account follows. The
   limit is 5,000 follows. PST-TL-003 already requires this step.

## 7. Moving a shard

```mermaid
sequenceDiagram
  participant O as Operator tool
  participant A as Source cell
  participant B as Destination cell
  participant D as Directory
  O->>A: Check that both schema versions are equal
  O->>B: Create the shard in state arriving
  A->>B: Copy rows of the shard, then stream changes
  Note over A,B: Users read and write at the source
  O->>B: Copy the shard's files
  O->>A: Stop worker claims for the shard
  O->>A: Set state moving, wait for open writes
  Note over A,B: Writes to this shard are blocked
  O->>A: Write a marker row
  A->>B: The marker row arrives last
  O->>B: Compare row counts and checksums
  O->>D: Set the new cell, increase the version
  O->>B: Set state active
  Note over A,B: Writes continue at the destination
  O->>A: Set state moved, delete the rows later
```

### States of a shard in a cell

```mermaid
stateDiagram-v2
  [*] --> arriving: destination created
  arriving --> active: directory updated
  [*] --> active: new shard
  active --> moving: writes blocked
  moving --> active: move cancelled
  moving --> moved: directory updated
  moved --> [*]: rows deleted
```

### The write block

Every write already inserts an audit event. The trigger on `audit_events` is
therefore one place to check the shard:

1. The trigger takes a shared advisory lock for the shard.
2. It reads the shard's state. If the state is not `active`, the transaction
   fails.
3. The move tool sets `moving`, then takes the exclusive lock. The tool gets
   the lock when the last open write ends.

Tables that are exempt from the audit rule need the same check in their own
trigger. Examples are `idempotency_ledger` and `federation_command_ledger`.

### Test of the method

A script moved one shard between two PostgreSQL 19.0 containers on one laptop.
Eight clients wrote during the move, four for each of two shards.

| Check | Result |
| --- | --- |
| Shard size | 200 users, 200,000 Timeline rows, about 19,000 posts |
| First copy and catch-up | 1.9 s |
| Writes blocked, total | 127 ms |
| Counts and checksums of all five tables | Identical |
| Rows of the other shard at the destination | 0 |
| Write to the moved shard at the source | Refused |
| Unaudited write at the destination | Refused |
| Failed writes in the other shard | 0 |

The test did not include files, workers, the directory, encryption keys, or a
network between hosts. The tool compared checksums after the 127 ms. A
checksum of a large shard takes longer, so compare most rows before the block.

At the measured copy rate, 100 GB takes about 35 minutes. This is a
straight-line estimate, and users keep writing during that time.

### Failure and return

- Before the directory update, cancel the move: set the source to `active` and
  drop the copy. No data is lost.
- After the directory update, the destination has new writes. To return, run a
  new move in the opposite direction.
- If the source fails during the copy, start again. The source stays the
  authority until the directory update.
- Move one small shard first. Then move the others one at a time.

### What users notice

| Move | Effect |
| --- | --- |
| Between cells of one region | A short write block. Sessions continue. |
| To another region | A short write block. Users sign in again and select the new region. |

A new region also needs a new build of both portals first, because each portal
compiles in its region table. Tell the users by email before the move.
Sign-in never reveals an account's region today, and this design keeps that
rule.

## 8. Files

- Object IDs are opaque and stay the same, so no row changes.
- Store the shard number with each object, for example as a key prefix. The
  tool can then list a shard's files.
- Cells in one region share SeaweedFS. A move between them copies no files.
- Between regions, copy files before the write block. Files never change after
  upload, so only new files remain for the end.

## 9. Actions across regions

No action needs a distributed transaction. Each business rule has one owner,
and that owner commits in one local transaction. Example: a Hub user in France
applies to an Opening in India.

```mermaid
sequenceDiagram
  participant U as Hub user
  participant F as User's cell
  participant I as Org's cell
  U->>F: Apply
  F->>F: Commit the pending command and its ID
  F->>I: Send the command
  I->>I: One transaction: application, audit, result, event
  I-->>F: Result
  F->>F: Commit the result
  F-->>U: Application submitted
  I-->>F: Event: update the status copy
  Note over F,I: After a lost reply, F sends the same ID.<br/>The Org's cell returns the stored result.
```

A distributed transaction would lock rows in both regions until both answer.
If one region stops, the other keeps its locks. This design avoids that.

The changes to the current protocol are small:

- A command or event names a destination shard in place of a tenant.
- Two shards use the same protocol when they are in the same cell. A later
  move then changes no behavior.
- Ledger rows move with their shard. A retry after a move finds the stored
  result.

## 10. Schema changes across cells

- Each cell upgrades alone. An unreachable cell upgrades when it returns, and
  before it serves traffic.
- Make each change in two releases. The first adds the new form. The second
  removes the old form after all cells run the first.
- Each mesh contract accepts the current and the previous version. Cells with
  different schemas can then exchange messages.
- Do not change the schema of a cell during a move. Logical replication
  [does not copy schema changes](https://www.postgresql.org/docs/19/logical-replication-restrictions.html).

The number of upgrades equals the number of cells. It does not grow with the
number of countries or shards.

## 11. Capacity

The Timeline is the largest table for each user that this review measured. A
full Timeline has 1,000 entries. In the test it used 465 KB: 158 KB of rows
and 307 KB of indexes.

| Timeline data for each user | 1 billion users | Cells at 4 TB each |
| --- | --- | --- |
| 100 KB (assumed average) | 100 TB | 25 |
| 465 KB (every Timeline full) | 465 TB | 117 |

These numbers include Timeline data only, and no standbys. The 4 TB limit is
an assumption. Test backup and restore time before you set it.

## 12. Benefits

| Benefit | Reason |
| --- | --- |
| A country move is a routine operation | It repeats one tested procedure for each shard |
| Other regions do not change | They store shard numbers, and the numbers stay the same |
| A merge of countries needs no copy | The country is a label |
| Growth needs no redesign | Add a cell and move shards to it |
| A failure affects fewer users | One cell fails, not a whole region |
| Workers can run in parallel | Each worker takes different shards |
| Fewer directory calls | The shard map is in memory |
| The team keeps its tools | PostgreSQL, sqlc, the audit rule, and the command protocol stay |

## 13. Tradeoffs

| Cost | Detail | Response |
| --- | --- | --- |
| Large schema change now | 109 tables get a column. Up to 161 foreign keys and 60 `ON CONFLICT` queries need review. | Do it before launch, while data is disposable |
| Weaker uniqueness | A key with `shard_id` allows one DID in two shards | The directory stays the authority for DID, handle, email, and domain |
| Slower writes | Each write takes one lock and reads one row more | Not measured alone. Measure it in profiling. |
| More fan-out events | An author sends one event for each shard with followers. Today the maximum is four, one for each tenant. | Each batch call carries up to 100 events for a cell |
| Region search reads several cells | Each cell answers, then the region merges the results | Add a search index for each region when measurements require it |
| Account moves stay expensive | Section 6 | Prefer label changes when a country splits |
| More systems to operate | Each cell needs standbys, backups, and monitoring | Automate cell creation before the second cell |
| A new trust rule | A cell proves that it holds a shard. The receiver trusts it for the accounts in that shard. | The mesh already excludes attacks between Vetchium tenants |
| Database access between regions | A move needs a PostgreSQL connection, and its role can read the whole source cell | First move the shard to an empty cell in the source region. Then connect only that cell. |

### What this design does not solve

A country move does not collect all data about the people of that country. An
application to a German Org stays with that Org, and so does the profile
snapshot. A reply copy stays with the post owner. Get legal advice on both.

## 14. Alternatives

| Option | Main benefit | Why not |
| --- | --- | --- |
| Keep one database for each tenant | No work | It has the problems in section 3 |
| One database for each country | Simple to explain | About 250 databases, most almost empty. India still does not fit in one. |
| PostgreSQL partitions by country | Built in | One primary still takes all writes. Each table needs about 250 partitions. |
| SQLite, one file for each shard | A move copies one file | All processes must run on the file's host, there is no built-in failover, and each file needs its own migration. 289 queries write inside `WITH`, which SQLite does not support. The [other document](../storage-architecture/README.md) compares engines in detail. |
| CockroachDB | Automatic placement | [Not open source since version 24.3](https://www.cockroachlabs.com/enterprise-license-update/) |
| YugabyteDB | Placement by row, [Apache 2.0 core](https://github.com/yugabyte/yugabyte-db/blob/master/LICENSE.md) | Its documentation lists [constraint triggers as unsupported](https://docs.yugabyte.com/stable/reference/configuration/postgresql-compatibility/). The audit rule needs them. All countries share one schema. |
| Citus | Moves shards between nodes | It [refuses triggers on tables distributed by a key](https://github.com/citusdata/citus/blob/main/src/backend/distributed/commands/trigger.c) by default. It has no rules for countries or regions. |

Citus and YugabyteDB can change. Check them again before a cell needs to grow
past one primary.

## 15. Build order

| Step | When | Work | Done when |
| --- | --- | --- | --- |
| 1 | Before launch | Add `shard_id`, new keys, and shard data keys. Replace stored tenant IDs. | All tests pass with two shards in each tenant |
| 2 | Before launch | Add the shard map to the directory. Address commands and events to shards. | Mesh tests pass with a stale map |
| 3 | Before launch | Build the shard move tool | CI moves a shard under load and compares both copies |
| 4 | Before launch | Add standbys and tested backups for each cell and the directory | A primary failure loses no committed data |
| 5 | When a region nears one cell's limit | Add the region router and a second cell | A shard moves between cells, and its sessions continue |
| 6 | When a country needs its own region | Build the region, then move its shards | The old region holds no shard with that label |
| 7 | When a user relocates or a country splits | Build the account move tool | A moved user's Timeline misses no post |

Steps 1 to 3 change pre-launch schemas. After launch, the same change needs a
migration of live data.

## 16. Open decisions

| # | Decision | Recommendation |
| --- | --- | --- |
| 1 | Does the data country come from the residence at signup? | Yes. Show it to the user. |
| 2 | Must a user in France use a region that France permits? | Get legal advice. Today a user can select any region. |
| 3 | When France gets a region, do French shards in `sgp` move too? | No. Those users selected `sgp`. |
| 4 | Do sessions continue after a move to another region? | No. A new sign-in keeps each token in one region. |
| 5 | How long does the source keep a moved shard? | 7 days, then delete it. Confirm the legal limit. |
| 6 | Where do Admin tables live when a region has two cells? | Decide in step 5 |

## 17. Not verified

- A move with real hosts, real shard sizes, files, and workers.
- The cost of the shard check on each write.
- The average Timeline size for each user.
- The effect of a long copy on disk use. The source keeps its change log until
  the destination reads it.
