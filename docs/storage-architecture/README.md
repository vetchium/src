# How Vetchium stores data

This document explains a proposed storage design to a new reader. It gives you
enough detail to agree with it or to argue against it.

Status: proposal. It is not built.

- Sections 1 to 4 explain the parts.
- Sections 5 to 8 show how data moves.
- Sections 9 to 11 give the arguments for and against.

## 1. The problem

Vetchium is a professional network and a jobs platform. It has two types of
account:

- A **Hub user** is a person. A Hub user has a profile, writes posts, follows
  other people, and applies for jobs.
- An **Org** is a company. An Org publishes Openings (job posts) and manages
  the applications that it receives.

The storage must meet these requirements:

| # | Requirement | Example |
| --- | --- | --- |
| R1 | Hold billions of accounts | India alone can have hundreds of millions |
| R2 | Keep each country's accounts in a selected location | Accounts of France stay in the European Union |
| R3 | Move a country later, with a short interruption | France gets its own data center |
| R4 | Accept that countries change | One country splits into two, or three become one |
| R5 | Let accounts in different places work together | A person in France applies to a company in India |
| R6 | Keep working when one location is down | A failure in India does not stop Germany |
| R7 | Use only free and open source software | No proprietary database service |

R2 and R5 oppose each other. R2 separates the data. R5 connects it. Most of
this design is about that conflict.

## 2. The parts

The design has four parts. Each part has one job.

| Part | What it is | Its job |
| --- | --- | --- |
| **Shard** | A numbered group of up to 1 million accounts. It has one country label. | The unit that moves |
| **Cell** | One PostgreSQL database with standby copies, and the servers that use it. It holds many shards. | The unit that runs, fails, and upgrades |
| **Region** | A hosting location, such as Germany. It has one or more cells and one file store. | The unit that a law applies to |
| **Directory** | One small global database. It knows where each account is. | The unit that finds things |

```mermaid
flowchart TB
  dir["Directory<br/>finds accounts, holds no profiles"]
  subgraph R1["Region: Germany"]
    subgraph C1["Cell"]
      A1["Shard 101<br/>German people"]
      A2["Shard 102<br/>French people"]
      A3["Shard 103<br/>German companies"]
    end
    F1[("File store")]
  end
  subgraph R2["Region: India"]
    subgraph C2["Cell"]
      B1["Shard 201<br/>Indian people"]
      B2["Shard 202<br/>Indian companies"]
    end
    subgraph C3["Cell"]
      B3["Shard 203<br/>Indian people"]
    end
    F2[("File store")]
  end
  dir --- R1
  dir --- R2
  R1 <-->|"private network"| R2
```

In this picture:

- French people are stored in Germany, in a shard of their own.
- India is too large for one database, so it has two cells.
- A small country needs one small shard. It does not need its own database.

### One idea explains the rest

**An account belongs to a shard. A shard is in a cell. Only the second fact
changes when a country moves.**

Every record that refers to an account stores its shard number. No record
stores a location. A shard can therefore move without a change to any record
in another place.

## 3. Who owns each record

Each record has exactly one owner account. The record is in the owner's shard.
Only the owner's cell can change it.

| Record | Owner |
| --- | --- |
| Profile, password, sessions | The Hub user |
| Post | The author |
| Order of the replies under a post | The author of the post |
| Timeline: the list of posts that a person sees | The reader |
| Opening | The Org |
| Application, interview, offer | The Org that receives the application |
| List of a person's own applications | The Hub user, as a **status copy** |

A status copy repeats facts that another account owns. It makes a page load
fast. It is never the authority, and it can be a few seconds late.

This rule has one large consequence: **no action must change two shards at the
same instant.** Section 6 shows why this matters.

## 4. How a request finds data

A request needs two lookups.

```mermaid
flowchart LR
  N["Name<br/>handle, email, or domain"] -->|"lookup 1: the directory"| S["Shard number<br/>102"]
  S -->|"lookup 2: the shard map"| P["Region: Germany<br/>Cell: 1<br/>Country: France"]
```

| | Lookup 1 | Lookup 2: the shard map |
| --- | --- | --- |
| Rows | One for each account: billions | One for each shard: thousands |
| Where | In the directory | In the directory, and in the memory of every server |
| Changes when | A person joins, or moves to a different country | A shard moves |

A server can have an old shard map. It then asks the wrong cell. That cell
answers "not here", and the server loads the new map and asks again. An old map
costs one more call. It never causes a wrong write, because a cell refuses
writes for a shard that it does not hold.

### What the directory keeps

The directory keeps handles, company domains, account IDs, and shard numbers.
It also keeps a keyed hash of each account email. The hash proves that an email
is unique, and nobody can read the address from it.

The directory does not keep passwords, profiles, posts, or applications.

## 5. Data flows for one account

### 5.1 A person joins

Handles and emails must be unique in the whole world. Only the directory can
decide that.

```mermaid
sequenceDiagram
  participant P as Person in France
  participant C as Cell in Germany
  participant D as Directory
  P->>C: Join, my country is France
  C->>C: Select an open shard with label France
  C->>D: Reserve this handle and email hash for shard 102
  D-->>C: Reserved
  C->>C: Create the account, not active
  C->>D: Activate
  D-->>C: Active
  C->>C: Activate the account
  C-->>P: Welcome
```

If the cell stops between two steps, a background job continues from the last
completed step. If nobody continues, the reservation expires.

### 5.2 A person uses their own data

```mermaid
sequenceDiagram
  participant P as Person
  participant R as Router in the region
  participant C as Cell
  P->>R: Request with a session token
  R->>R: Read the shard number from the token
  R->>C: Forward
  C->>C: Check the session, read or write in one database
  C-->>P: Answer
```

This is the most common flow. It uses one region, one cell, and one database.
It does not call the directory. A region with one cell needs no router.

## 6. Data flows between accounts

### 6.1 A person applies for a job in another region

The Org owns the application. The Org's cell therefore makes the decision, and
it does so in one local transaction.

```mermaid
sequenceDiagram
  participant P as Person
  participant F as Person's cell in Germany
  participant I as Org's cell in India
  P->>F: Apply
  F->>F: Save the command with a unique ID
  F->>I: Command: apply
  I->>I: One transaction: check the rules,<br/>save the application, save the answer
  I-->>F: Accepted
  F-->>P: You applied
  I-->>F: Later: event with the new status
  F->>F: Update the status copy
```

**A lost answer.** The network can fail after India saves the application.
Germany then does not know the result.

```mermaid
sequenceDiagram
  participant F as Person's cell in Germany
  participant I as Org's cell in India
  F->>I: Command 77: apply
  I->>I: Save the application and the answer
  I--xF: The answer is lost
  Note over F: The person sees: pending
  F->>I: Command 77 again
  I->>I: Command 77 is already done
  I-->>F: The saved answer: accepted
```

The ID makes a repeat safe. The person gets one application, not two.

### 6.2 A person writes a post

A post can have many readers in many shards. The author's cell does not write
to each reader. It sends one event to each shard that has followers.

```mermaid
flowchart LR
  A["Author's cell<br/>saves the post"] -->|"1 event"| S1["Shard 101<br/>40 followers"]
  A -->|"1 event"| S2["Shard 201<br/>900 followers"]
  A -->|"1 event"| S3["Shard 203<br/>12 followers"]
  S1 --> T1["Adds the post ID<br/>to 40 Timelines"]
  S2 --> T2["Adds the post ID<br/>to 900 Timelines"]
  S3 --> T3["Adds the post ID<br/>to 12 Timelines"]
```

A Timeline holds post IDs. It does not hold the text.

### 6.3 A person reads their Timeline

```mermaid
sequenceDiagram
  participant P as Reader
  participant C as Reader's cell
  participant X as Author's cell, Germany
  participant Y as Author's cell, India
  P->>C: Show my Timeline
  C->>C: Read the newest post IDs
  par One call for each cell
    C->>X: Text of posts 1, 4 and 5
    X-->>C: Text
  and
    C->>Y: Text of posts 2 and 3
    Y-->>C: Text
  end
  C-->>P: One page
```

If India does not answer in time, the page shows the other posts and a notice.
A deleted post disappears everywhere at once, because its text has one source.

### 6.4 What is immediate and what is late

| Fact | When it is correct |
| --- | --- |
| Your own profile, posts, and settings | At once |
| The result of an application | At once, or "pending" if the other region does not answer |
| The status copy of an application | Usually after seconds |
| A new post in a follower's Timeline | After up to 2 minutes, as a target |
| Follower and reply counts | After up to 1 minute, as a target |

## 7. Moving data

### 7.1 A shard moves

PostgreSQL can copy selected rows to another database and then send each new
change. The design uses that function with a filter on the shard number.

```mermaid
sequenceDiagram
  participant T as Move tool
  participant A as Old cell
  participant B as New cell
  participant D as Directory
  A->>B: Copy the shard, then send each change
  Note over A,B: People continue to work. This step can take hours.
  T->>A: Refuse new writes for this shard
  A->>B: Send the last changes
  T->>B: Check that both copies are equal
  T->>D: Shard 102 is now in the new cell
  T->>B: Accept writes
  Note over A,B: Only this shard stopped, and only for writes.
```

A test moved a small shard between two PostgreSQL 19 databases under load.
Writes stopped for 127 ms, and both copies were equal. Section 11 lists what
the test did not cover.

After a move to another region, people must sign in again and select the new
region. A move inside a region does not require it.

### 7.2 Countries change

```mermaid
flowchart TB
  Q{"What changed?"}
  Q -->|"A country gets its own region"| A["Move its shards"]
  Q -->|"Countries merge"| B["Change the labels"]
  Q -->|"A country splits"| C{"Does each shard fit<br/>one new country?"}
  C -->|"yes"| B
  C -->|"no"| D["Move single accounts<br/>to new shards"]
  A --> A1["Cost: medium<br/>No change in other regions"]
  B --> B1["Cost: low<br/>No data moves"]
  D --> D1["Cost: high<br/>Each account gets a new shard number"]
```

The last case is the expensive one. Other shards hold the old shard number of
each moved account. The account's follows must be sent again, up to 5,000 for
each person.

## 8. When something fails

| Failure | What stops | What continues |
| --- | --- | --- |
| One database server | Its cell, until a standby takes over | All other cells |
| One full region | All accounts in that region | All other regions. Their pages miss the posts from the failed region. |
| The network between two regions | Actions between them become "pending" | All work inside each region |
| The directory | New accounts, new handles, and moves | Sign-in, reading, writing, and actions between regions |
| A background job | Late Timelines and status copies | All direct actions |

### Upgrades

Each cell upgrades its own database. No upgrade needs all cells at once. An
unreachable cell upgrades when it returns, before it serves people.

This freedom has a cost. Two versions run at the same time, so each message
format must work with the current and the previous version.

## 9. The main decisions, for debate

Each decision has the best argument on both sides. The last line names the
evidence that must change the decision.

### 9.1 Use many separate databases, not one worldwide database

- **For:** A failed region cannot stop another. Each database is a normal
  PostgreSQL database that many engineers know.
- **Against:** The application must do work that a distributed database can do.
  It must send commands, repeat them, and handle "pending". Each new feature
  between accounts must follow these rules.
- **Change the decision if:** many features need two owners to agree at the
  same instant.

### 9.2 Move shards, not countries and not single accounts

- **For:** A shard has a limited size, so each move has a limited time and
  risk. One small shard can go first as a test.
- **Against:** A shard is one more concept, and it must be in every table. Many
  countries never need a move, and their shards then give little benefit.
- **Change the decision if:** we are sure that no country will move and that
  each region fits in one database.

### 9.3 Use the country as a label, not as the storage key

- **For:** Labels are easy to change. Countries and their codes change. A code
  was reused once: `CS` was Czechoslovakia, and later
  [Serbia and Montenegro](https://datatracker.ietf.org/doc/statement-iab-2003-09-25-iso-cs-code/).
- **Against:** A country key is easier to explain to an auditor. "All rows with
  `FR`" is a simpler sentence than "all shards with label `FR`".
- **Change the decision if:** a law requires the country in each row.

### 9.4 Do not use distributed transactions

- **For:** A distributed transaction holds locks in two regions until both
  answer. A slow region then slows the other one.
- **Against:** People can see "pending". A status copy can be late. Developers
  must understand both.
- **Change the decision if:** a rule appears that no single account can own.

### 9.5 Send events to shards, then build each Timeline before it is read

- **For:** Reading is fast and common. One event serves all followers in a
  shard.
- **Against:** Timelines use the most storage of all measured data. Many of
  them belong to people who seldom return.
- **Change the decision if:** most people are inactive. Timelines could then be
  built on request for them.

### 9.6 Keep one global directory

- **For:** Something must decide that a handle or an email is unique. The
  directory holds little data and no profiles.
- **Against:** It is the only part that all regions share. New accounts stop
  when it is down. One country operates it, and that can be a political or
  legal problem.
- **Change the decision if:** a country forbids its account hashes and handles
  outside its borders.

## 10. Compare the alternatives

The proposal contains two separate choices. You can accept one and reject the
other.

1. **The arrangement:** how the data is divided. The proposal divides it into
   shards and cells.
2. **The engine:** which database runs in each cell. The proposal uses
   PostgreSQL.

```mermaid
flowchart TB
  Q1{"Who divides the data<br/>between locations?"}
  Q1 -->|"The application"| E{"Which engine<br/>runs in each cell?"}
  Q1 -->|"The database"| D["Distributed database<br/>section 10.4"]
  E --> S["Transactional engines<br/>PostgreSQL, SQLite<br/>section 10.2"]
  E --> A["Analytical engines<br/>DuckDB, ClickHouse<br/>section 10.3"]
```

The facts below come from documentation, licence files, and one small test.
The judgments are ours. Challenge any of them.

### 10.1 The work that the database must do

An engine is good or bad only for a given type of work. This is the main work:

| # | Work | What the engine needs |
| --- | --- | --- |
| W1 | Find one session, one profile, or one post | A fast read of one row by its key |
| W2 | Save an application, its audit record, and its event together | A transaction over several tables |
| W3 | Give two applicants the next number, never the same one | Safe changes to one row by several writers |
| W4 | Refuse a second application by the same person | A unique rule that is checked at once |
| W5 | Add one post to thousands of Timelines | Large inserts that do not stop other work |
| W6 | Change or erase one person's data | Fast updates and deletes of single rows |
| W7 | Continue after a server fails | A standby that has all confirmed data |
| W8 | Count and compare across millions of rows | Fast scans of a few columns |

W1 to W7 are **transactional** work. They touch few rows and must be exact.
W8 is **analytical** work. It reads many rows and changes none. Most of
Vetchium's work is W1 to W7.

### 10.2 Transactional engines in a cell

#### PostgreSQL

PostgreSQL does W1 to W7. Many clients write at the same time from several
servers. Two writers wait for each other only when they change the same row. It
can make each commit wait until a standby has the data (W7).

- **Weak points:** one primary takes all writes of a cell. It needs regular
  cleanup of old row versions, and connections use memory. It is slow at W8 on
  large tables.

#### SQLite, one file for each shard

This option deserves a fair hearing, because its best property is the one that
this design needs. A shard is one file, so a move copies one file.

**How many writers does it allow?** WAL mode lets readers continue during a
write. It does not let two writers work at once. The SQLite documentation says
that there [can only be one writer at a time](https://www.sqlite.org/wal.html).
A separate branch of SQLite has
[`BEGIN CONCURRENT`](https://sqlite.org/hctree/doc/begin-concurrent/doc/begin_concurrent.md),
which allows several. The [release history](https://www.sqlite.org/changes.html)
up to version 3.55.0 does not list it.

We tested version 3.54.1 in WAL mode on one laptop. Each transaction added a
post, a Timeline row, and an audit record.

| Test | Transactions each second | Longest wait |
| --- | --- | --- |
| 1 writer, 1 file | 11,382 | 10 ms |
| 8 writers, 1 file | 10,940 | 2,854 ms |
| 8 writers, 8 files | 18,860 | 293 ms |

- A second writer got `database is locked` while the first was open. A reader
  continued.
- More writers on one file gave no more speed. They only waited longer.
- **One writer is still fast enough for one shard.** Assume 1 million accounts
  with 50 writes each day. Assume a peak of five times the average. That is
  about 2,900 writes each second.

A production disk can give lower numbers than this laptop.

The single writer is therefore not the reason to reject SQLite. These are the
reasons:

| Reason | Effect |
| --- | --- |
| All users of a file must be [on the same host](https://www.sqlite.org/wal.html) | API servers and background jobs on other hosts cannot open it. We must write a database server in front of the files. |
| No standby is included (W7) | [Litestream](https://litestream.io/tips/) copies changes after the commit, so a failure can lose the last ones. |
| [rqlite](https://rqlite.io/docs/faq/) adds safe copies | It is a server again, and all writes go through one leader. The simple file is gone. |
| Fewer safety functions | It has no deferred triggers and no database roles. PostgreSQL can refuse a commit that has no audit record. With SQLite, only the application can. |
| One schema upgrade for each file | 1,000 shards need 1,000 upgrades. With PostgreSQL, 25 to 117 cells need one each. |
| A question across shards opens many files | Search and Admin pages must read each file and merge the answers. |

[Turso](https://github.com/tursodatabase/turso) is a new database that is
compatible with SQLite and has concurrent writes. Its authors have not
declared version 1.0. It removes the limit that matters least here, and the
other reasons stay.

**Verdict:** possible, but we would build the server, the failover, and the
upgrade tool ourselves. PostgreSQL already includes the first two.

**SQLite wins if:** each server owns its shards alone, and a loss of the last
second of data is acceptable.

### 10.3 Analytical engines: DuckDB and ClickHouse

Both engines are open source and fast at W8. Both store data by column. A query
over one column then reads only that column. The same layout makes W1 and W6
slower, because one row is spread over many places.

#### DuckDB

DuckDB runs inside a program, like SQLite, and has the MIT licence.

- It has real transactions over several tables.
- One process can write with many threads. Version 2.0 also has
  [a server mode for several processes](https://duckdb.org/docs/2.0/connect/concurrency.html).
- Two writers that change the same row do not wait. The second one
  [fails and must start again](https://duckdb.org/docs/2.0/connect/concurrency.html).
  W3 meets this case often, for example on a popular Opening.
- Its authors [design it for analytical queries](https://duckdb.org/why_duckdb).

**Verdict:** not as the main store. It is a good tool for reports on exported
files, and it needs no server for that.

#### ClickHouse

ClickHouse is a server with the Apache 2.0 licence. It can use many machines.

- Its documentation lists
  [no full transactions](https://clickhouse.com/docs/about-us/distinctive-features)
  as a disadvantage. [Transaction support is experimental](https://clickhouse.com/docs/guides/developer/transactional)
  and does not cover replicated tables. This fails W2.
- It does not check for an existing key before an insert.
  [Duplicates disappear later](https://clickhouse.com/docs/guides/developer/deduplication).
  This fails W4: one person could have two applications.
- It is [not efficient for single rows](https://clickhouse.com/docs/about-us/distinctive-features),
  and it lacks fast single updates and deletes. This fails W1 and W6.

**Verdict:** not as the main store. It is the strongest choice for W8 at large
size.

#### Where they fit: beside PostgreSQL

An analytical engine can be a second store in each region. It gets a copy of
selected data and is never the authority.

```mermaid
flowchart LR
  subgraph region["One region"]
    U["People and Orgs"] -->|"W1 to W7"| P[("PostgreSQL cells<br/>the authority")]
    P -->|"stream of changes"| CH[("ClickHouse<br/>a copy, seconds late")]
    CH -->|"W8"| R["Reports, usage counts,<br/>abuse detection"]
  end
```

- The copy tool can be [Debezium](https://github.com/debezium/debezium)
  (Apache 2.0) or [PeerDB](https://github.com/PeerDB-io/peerdb) (AGPL).
- The copy must stay in the same region. A shard move must also remove the
  shard from the old copy and build it in the new one.
- An erased person must also disappear from the copy.
- **Add it when** a report slows a cell, and a PostgreSQL standby cannot serve
  that report.

### 10.4 Distributed databases

These systems divide the data themselves. They replace the arrangement, not
only the engine.

| System | Licence | For | Against |
| --- | --- | --- | --- |
| YugabyteDB | [Apache 2.0 core](https://github.com/yugabyte/yugabyte-db/blob/master/LICENSE.md) | PostgreSQL language. It can [place rows by location](https://docs.yugabyte.com/stable/explore/multi-region-deployments/row-level-geo-partitioning/) and commit across locations. | [No constraint triggers](https://docs.yugabyte.com/stable/reference/configuration/postgresql-compatibility/). All countries share one system and one schema. |
| TiDB | Apache 2.0 | It can [place data by region](https://docs.pingcap.com/tidb/stable/placement-rules-in-sql/). | MySQL language, [with no triggers or stored procedures](https://docs.pingcap.com/tidb/stable/mysql-compatibility/) |
| Citus | [AGPL](https://github.com/citusdata/citus/blob/main/LICENSE) | An extension of PostgreSQL. It moves shards between nodes. | All nodes form one cluster with shared control data. It fits inside one region, not across the world. |
| Vitess | Apache 2.0 | It divides MySQL by key | MySQL language. It is a layer to operate over many MySQL servers. |
| FoundationDB | Apache 2.0 | Strict transactions over many machines | It stores keys and values, with no SQL. A transaction has a limit of [5 seconds and 10 MB](https://apple.github.io/foundationdb/known-limitations.html). |
| Cassandra | Apache 2.0 | It accepts writes in many locations | [Writes become equal later](https://cassandra.apache.org/doc/latest/cassandra/architecture/guarantees.html). The stable version 5.0 has no general transactions, so it fails W2. Version 6 adds them, but we found only a test release. Check it again. |
| CockroachDB | [Not open source](https://www.cockroachlabs.com/enterprise-license-update/) | It can place rows by location | It fails R7 |
| ScyllaDB | [Source available](https://github.com/scylladb/scylladb/blob/master/LICENSE-ScyllaDB-Source-Available.md) | A faster form of Cassandra | It fails R7 |
| MongoDB | [Server Side Public License](https://github.com/mongodb/mongo/blob/master/LICENSE-Community.txt) | Flexible documents | It fails R7: this licence is not an approved open source licence |

**YugabyteDB is the strongest alternative.** It would remove commands,
"pending", and most of the move tool. The debate is about three costs:

1. **Shared failure.** One fault or one wrong command in the system can affect
   all countries. Separate cells limit it to one cell.
2. **Distance.** A transaction over two regions waits for the network several
   times. We assume 100 to 250 ms for each round trip between distant regions.
3. **Independence.** A country that requires its own separate system cannot
   share a cluster with others.

If you give these costs a low weight, choose YugabyteDB.

### 10.5 The arrangements against the requirements

This table compares ways to divide the data. R7 depends on the engine, so it is
not here.

| Arrangement | R1 size | R3 move a country | R4 countries change | R6 failures stay local |
| --- | --- | --- | --- | --- |
| **Shards in cells** | Yes | Yes | Mostly. Some splits are expensive. | Yes |
| One database for each country | No. India is too large. | Yes | No. A split or merge changes databases. | Yes |
| One database for each region | No | No. Rows of many countries are mixed. | No | Yes |
| One database for each account | Yes | Yes, but with millions of moves | Yes | Yes |
| One worldwide distributed database | Yes | Yes | Partly. The location is often part of each key. | Partly |

One database for each account looks best in this table. It fails elsewhere: a
schema upgrade then runs billions of times. An Org's many employees also share
one database, so large Orgs still need a normal server.

### 10.6 Result

| Need | Choice | Change it if |
| --- | --- | --- |
| Arrangement | Shards in cells | Many features need two owners to agree at the same instant |
| Main engine | PostgreSQL | One cell cannot hold one shard, or a test shows that another engine is much cheaper to operate |
| Reports | None at first, then ClickHouse in each region | Reports stay small. DuckDB or a standby is then enough. |
| Search | PostgreSQL at first, then a search index in each region | PostgreSQL search stays fast enough |

The two choices are separate. If a better engine appears, one cell can use it
while the others keep PostgreSQL. Shards, commands, and events do not depend on
the engine. The move tool does, so it needs a new copy method.

## 11. Known weak points

Start here if you want to argue against the design.

### Limits that no tuning removes

1. **A country move does not move all data about its people.** An application
   to an Indian Org stays in India, with a copy of the profile at that time.
2. **A split country can need millions of single account moves.** Each one
   changes data in other shards.
3. **The application carries the complexity.** A developer who breaks the
   ownership rule can create a fault that no database detects.
4. **More databases need more operations.** Each cell needs standbys, backups,
   monitoring, and upgrades.
5. **Search is harder.** A search in a large region must ask each cell and
   merge the answers.

### Numbers to challenge

| Number | Value | Source |
| --- | --- | --- |
| Accounts in a shard | 1 million, or 200 GB if that comes first | Assumption |
| Data in a cell | 4 TB | Assumption |
| Full Timeline, 1,000 entries | 465 KB | Measured on test data |
| Average Timeline | 100 KB | Assumption |
| Cells for 1 billion Hub users | 25 with average Timelines, 117 with full ones | Calculated, Timeline data only |
| Copy time for 100 GB | About 35 minutes | Calculated from a small test |
| Write stop in a move | 127 ms | Measured with 200 accounts on one laptop |

### Not tested

- A move between real data centers, with files and background jobs.
- A shard with 1 million accounts.
- The extra cost of the shard check on each write.
- A failure in the middle of a move.
- Any database other than PostgreSQL and SQLite.

## 12. Questions for reviewers

1. Is "pending" acceptable to a person who applies for a job? For how long?
2. Is the residence at signup the correct source for the country label?
3. Can a person in France select a region outside the European Union?
4. Is 1 million accounts the correct shard size? A smaller shard moves faster,
   but a post then needs more events.
5. Who operates the directory, and in which country?
6. Must a moved person sign in again, or is that too much friction?
7. Which rule in the product could need two owners at the same instant? One
   good example is the strongest argument against this design.

## 13. Words in this document

| Word | Meaning |
| --- | --- |
| Analytical engine | A database that is fast at counting and comparing many rows |
| Command | A request from one cell to another to change a record. It has a unique ID. |
| Event | A message that reports a completed change |
| Handle | The permanent public name of a Hub user |
| Shard map | The table that gives the cell, region, and country of each shard |
| Standby | A copy of a database that takes over after a failure |
| Schema | The definition of the tables in a database |
| Status copy | A record that repeats facts from another shard. It is not the authority. |
| Transaction | A set of changes that all succeed or all fail |
