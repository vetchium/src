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
- The file store holds pictures and documents. The database holds only the ID of
  each file. [SeaweedFS](https://github.com/seaweedfs/seaweedfs) (Apache 2.0)
  can do this job.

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

A Timeline holds post IDs. It does not hold the text. It keeps the newest 1,000
posts.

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
  A->>B: Copy the shard and its files, then send each change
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

A session is valid in one region only, so a stolen session has a limited use.
After a move to another region, people must sign in again. A move inside a
region does not require it.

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
each moved account. The person's follow list must be sent to them again.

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
- **Against:** Timelines use much storage. Many of them belong to people who
  seldom return.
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

The design makes two separate choices. You can accept one and reject the
other.

1. **The arrangement:** how the data is divided between locations.
2. **The engine:** which database runs in each cell.

```mermaid
flowchart TB
  Q1{"Who divides the data<br/>between locations?"}
  Q1 -->|"The application"| E{"Which engine<br/>runs in each cell?"}
  Q1 -->|"The database"| D["One distributed database<br/>section 10.2"]
  E --> S["An engine for exact changes<br/>section 10.3"]
  E --> A["An engine for reports<br/>section 10.4"]
```

### 10.1 The arrangement

| Arrangement | R1 size | R3 move a country | R4 countries change | R5 work together | R6 failures stay local |
| --- | --- | --- | --- | --- | --- |
| **Shards in cells** | Yes | Yes | Mostly. Some splits are expensive. | Yes, with commands and events | Yes |
| One database for each country | No. India is too large. | Yes | No. Each split or merge rebuilds databases. | Yes, with commands and events | Yes |
| One database for each region | No. A region can be too large. | No. The country's rows must be found in every table. | No | Yes, with commands and events | Yes |
| One database for each account | Yes | Yes, with millions of moves | Yes | Yes, with commands and events | Yes |
| One distributed database | Yes | Yes | Partly. The location is often part of each key. | Yes, built in | Partly. All regions share one system. |

One database for each account looks good in this table. Its problem is
operation. Each change to the table structure must run once for each account,
which is billions of times.

### 10.2 One distributed database

A distributed database looks like one database and stores rows in many
locations. It can change rows in two regions in one transaction.

| System | Licence | Strength | Weakness for these requirements |
| --- | --- | --- | --- |
| YugabyteDB | [Apache 2.0 core](https://github.com/yugabyte/yugabyte-db/blob/master/LICENSE.md) | It can [keep each row in a selected location](https://docs.yugabyte.com/stable/explore/multi-region-deployments/row-level-geo-partitioning/) | All countries depend on one system |
| TiDB | Apache 2.0 | It can [place data by region](https://docs.pingcap.com/tidb/stable/placement-rules-in-sql/) | All countries depend on one system. Each write asks [one leader for a time value, twice](https://docs.pingcap.com/tidb/stable/multi-data-centers-in-one-city-deployment/). That leader is far from most regions. |
| Cassandra | Apache 2.0 | It accepts writes in every location | Copies [become equal later](https://cassandra.apache.org/doc/latest/cassandra/architecture/guarantees.html). Version 5.0 has no general transactions. Version 6 adds them, but we found only a test release. |
| FoundationDB | Apache 2.0 | Strict transactions over many machines | It stores keys and values only. A transaction is limited to [5 seconds and 10 MB](https://apple.github.io/foundationdb/known-limitations.html). |
| Citus, Vitess | [AGPL](https://github.com/citusdata/citus/blob/main/LICENSE), Apache 2.0 | They divide PostgreSQL (Citus) or MySQL (Vitess) over many servers | They help inside one region. They do not decide where a country lives. |

Three known systems fail R7, because their licences are not open source:
[CockroachDB](https://www.cockroachlabs.com/enterprise-license-update/),
[ScyllaDB](https://github.com/scylladb/scylladb/blob/master/LICENSE-ScyllaDB-Source-Available.md),
and [MongoDB](https://github.com/mongodb/mongo/blob/master/LICENSE-Community.txt).

**YugabyteDB is the strongest alternative.** With it, an application from
France to India is one transaction. The design then needs no commands, no
"pending", and no move tool. It has three costs:

1. **Shared failure.** One wrong command or one fault in the system can affect
   every country. With cells, it affects one cell.
2. **Distance.** A transaction over two regions waits for the network several
   times. We assume 100 to 250 ms for each wait between distant regions.
3. **Independence.** A country can require a system that it does not share. A
   cell can leave the group. A part of one database cannot.

If these three costs are small to you, YugabyteDB is the better choice.

### 10.3 The engine: exact changes

Most of the work in a cell reads or changes a few rows, and must be exact.

| Work in a cell | PostgreSQL | MySQL | SQLite | DuckDB | ClickHouse |
| --- | --- | --- | --- | --- | --- |
| Find one profile or one post | Fast | Fast | Fast | Slower | Slow |
| Save an application, its answer, and its event together | Yes | Yes | Yes | Yes | Experimental |
| Refuse a second application at once | Yes | Yes | Yes | Yes | No |
| Give two applicants different numbers at the same time | Yes | Yes | Yes, one after the other | The second one fails and repeats | No |
| Let several servers use one database | Yes | Yes | No | Yes, in server mode | Yes |
| Continue on a standby after a failure | Built in | Built in | Needs another tool | Needs another tool | Built in |
| Copy one shard while people use it | Built in, by row | Built in, by database | Copy one file | Copy one file | Not designed for it |

#### PostgreSQL

PostgreSQL meets every row. Its built-in copy function can
[select rows by a filter](https://www.postgresql.org/docs/19/logical-replication-row-filter.html).
One database can then hold many shards, and each shard can still move alone.

Its weak points are one primary for all writes of a cell, regular cleanup of
old rows, and slow reports over large tables.

#### MySQL

MySQL is close to PostgreSQL. Its copy function selects databases and tables,
but not rows. Each shard must then be a separate database inside the server.
Each change to the table structure must run once for each shard.

#### SQLite

SQLite stores one shard in one file, so a move copies one file. No other engine
makes a move so simple.

- One file allows [one writer at a time](https://www.sqlite.org/wal.html), and
  readers continue. This is enough for one shard. In a small test, one file
  accepted about 11,000 transactions each second.
- All programs that use a file must run on
  [the same host](https://www.sqlite.org/wal.html). A group of servers needs an
  extra service in front of the files.
- A standby needs another tool. [Litestream](https://litestream.io/tips/)
  copies changes after they are saved, so a failure can lose the last ones.
  [rqlite](https://rqlite.io/docs/faq/) keeps safe copies, but it is a database
  server again.

**Choose SQLite if:** one server can own a shard alone, and a loss of the last
second of data is acceptable.

### 10.4 The engine: reports

DuckDB and ClickHouse store data by column. They are fast when a question reads
one column of many millions of rows. "How many Openings did each country have
last month?" is such a question.

The same layout makes them a poor main store for this product:

- **DuckDB** (MIT licence) is
  [designed for analytical queries](https://duckdb.org/why_duckdb). When two
  writers change one row, [the second one fails](https://duckdb.org/docs/2.0/connect/concurrency.html)
  and must repeat its work.
- **ClickHouse** (Apache 2.0) has
  [no full transactions](https://clickhouse.com/docs/about-us/distinctive-features),
  and [duplicates disappear later](https://clickhouse.com/docs/guides/developer/deduplication).
  One person could have two applications for one Opening.

They are good at a second job. A region can send a copy of selected data to
ClickHouse and run reports there.

```mermaid
flowchart LR
  subgraph region["One region"]
    U["People and Orgs"] -->|"reads and changes"| P[("PostgreSQL cells<br/>the authority")]
    P -->|"stream of changes"| CH[("ClickHouse<br/>a copy, seconds late")]
    CH --> R["Reports and<br/>abuse detection"]
  end
```

Two rules apply to this copy. It stays in the region of its source. When a
person or a shard leaves the source, it also leaves the copy.

The design does not need ClickHouse on the first day. It is useful when reports
make a cell slow. For small reports, DuckDB can read exported files without a
server.

### 10.5 Result

| Need | Choice | Main reason | Change it if |
| --- | --- | --- | --- |
| Arrangement | Shards in cells | A fault stays in one cell, and a country can move | Many features need two owners to agree at the same instant |
| Engine | PostgreSQL | One database holds many shards, and each can move alone | Another engine is much cheaper to operate in a test |
| Reports | ClickHouse, when reports make a cell slow | It is fast at this work | Reports stay small |

The strengths and weaknesses come from the documentation of each system. The
judgments are ours. Challenge any of them.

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
| Full Timeline, 1,000 posts | 465 KB | Measured on test data |
| Average Timeline | 100 KB | Assumption |
| Cells for 1 billion Hub users | 25 with average Timelines, 117 with full ones | Calculated, Timeline data only |
| Copy time for 100 GB | About 35 minutes | Calculated from a small test |
| Write stop in a move | 127 ms | Measured with 200 accounts on one laptop |

### Not tested

- A move between real data centers, with files and background jobs.
- A shard with 1 million accounts.
- The extra cost of the shard check on each write.
- A failure in the middle of a move.
- The alternatives in section 10, except one small test of SQLite.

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
