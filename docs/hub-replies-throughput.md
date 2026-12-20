# Hub replies: deadlock and throughput

Status: working file for a later change. It is not a rule yet.
`agent-guides/posts.md` stays the rule until the change lands.

- When the design is built, move the rules to `agent-guides/posts.md`.
- Then delete this file.

## 1. How the problems were found

The first profiling run on three VMs (2026-12-19) showed them:

| Run | Result |
| --- | --- |
| `seed-content`, 20 VUs, 2,000 Hub iterations | 10 of 3,692 `POST /api/hub/posts/reply` answered `500` after about 1 s |
| `timeline`, 50 iterations/s, 10 min | 27,000 iterations, 0 failures, p99 29 ms |

hub-api logged `federation command hub-post-reply-register: lock post: ERROR:
deadlock detected (SQLSTATE 40P01)`. The PostgreSQL logs named both sides.

## 2. Problems

### P1. Deadlock between a reply and the fanout worker

A reply and `fan-out-hub-posts` lock the same two rows in opposite orders.

Reply transaction, when the replier and the post owner share a tenant:

1. `Prepare` runs `LockHubUserForPosting`: `FOR UPDATE` on the replier's
   `hub_users` row (`backend/internal/hubreplies/hubreplies.go:140`).
2. The local authority runs `handleRegister` in the same transaction
   (`backend/internal/federation/commands/sender.go:261`).
3. `GetHubPostForReply` takes `FOR UPDATE` on the post
   (`backend/internal/hubreplies/hubreplies.go:249`).

Fanout transaction (`backend/internal/workers/fan_out_hub_posts.go`):

1. `ListHubPostsToFanOut` claims up to 100 posts with
   `FOR UPDATE OF p SKIP LOCKED`.
2. For each post, `SetHubPostFanoutCursor` updates the row.
3. `MarkHubPostFanoutDone` updates the same row again.
4. The old row version now belongs to this transaction. PostgreSQL then
   re-runs the foreign-key check `hub_posts.author_hub_user_did → hub_users`.
5. The check takes `FOR KEY SHARE` on the author's `hub_users` row.
   `FOR KEY SHARE` conflicts with `FOR UPDATE`.

The cycle needs a replier R who replies to post P while the worker holds P
and also holds a post by R that waits for fanout:

| Step | Reply | Worker |
| --- | --- | --- |
| 1 | | claims P and R's post Q |
| 2 | locks R's `hub_users` row | |
| 3 | waits for P | |
| 4 | | second update of Q waits for R's `hub_users` row |

PostgreSQL waits `deadlock_timeout` (1 s) and aborts one side.

| Tenant | Deadlocks | Reply aborted (`500`) | Worker aborted |
| --- | --- | --- | --- |
| `sgp` | 12 | 9 | 3 |
| `deu` | 2 | 1 | 1 |

An aborted worker loses its whole commit (up to 100 posts and 1,000 events)
and repeats it on the next tick. Users do not see that cost.

`seed-content` shows the cycle often: each user follows, posts three times,
and replies in a short time. `timeline` replies at about 2.5/s across 2,000
users, so the cycle is rare there. It can still occur.

### P2. Replies to one post run one at a time

`handleRegister` holds `FOR UPDATE` on the post for the whole transaction.
It then updates `reply_count` on the post and `child_count` on the parent
reply. An `UPDATE` locks the row until commit, so removing only the
`FOR UPDATE` does not help. All replies to one popular post queue on one
row.

### P3. A reply waits for a whole fanout commit

The fanout claim holds `FOR UPDATE` on up to 100 `hub_posts` rows. A reply
insert checks its foreign key to the post with `FOR KEY SHARE`. That check
waits until the fanout commit ends.

### P4. Counter updates rewrite the whole post row

`reply_count`, `quote_count`, `repeat_count`, `fanout_cursor`, and
`fanout_done_at` live on `hub_posts`. PostgreSQL writes a new version of the
full row, body and tags included, on each counter change.

### P5. The posting lock conflicts with foreign-key checks

`LockHubUserForPosting` (`backend/internal/db/queries/hub_posts.sql:7`) uses
`FOR UPDATE`. It serializes one user's posts and replies for the 24-hour caps
(PST-POS-003, PST-RPL-001). Every insert that references that user takes
`FOR KEY SHARE`, so the lock blocks unrelated writes and allows cycles like P1.

### P6. Audit rows per reply

A same-tenant reply writes two or three audit rows. After P1 to P5 are fixed,
audit inserts can become the next limit. Measure before changing them.

## 3. Discussion summary

### 3.1 Small fix for P1

Two changes, each enough to break the cycle:

| Change | Effect |
| --- | --- |
| `LockHubUserForPosting`: `FOR NO KEY UPDATE` instead of `FOR UPDATE` | The cap lock no longer conflicts with foreign-key checks |
| Fanout: set the cursor and the done time in one `UPDATE` | The worker updates a row once, so no foreign-key re-check runs |

The recommendation was both, plus a database test that runs a reply and a
fanout commit at the same time. The developer chose to wait for the larger
design in 3.3.

### 3.2 Can posts and replies work without locks?

Not fully. Each `INSERT` and `UPDATE` locks the rows it writes. Each lock
today protects a rule:

| Lock | Protects | Lock-free option | Cost |
| --- | --- | --- | --- |
| Author's `hub_users` row | 24-hour caps | Count without a lock | A cap can overshoot by the user's parallel requests |
| | | `SERIALIZABLE` | Every caller must retry, the federation path included |
| | | `pg_advisory_xact_lock` on the DID | Keeps exact caps; foreign-key checks never take it |
| Post and parent reply rows | State checks and counters | Counters off the row; plain reads | Counts lag; a reply can race a close or a removal |

### 3.3 Product decisions

- A reply may land for a few seconds after the owner closes replies.
- Reply counts may lag, if they become correct later.
- The 24-hour caps are enforced eventually and can overshoot by one user's
  in-flight requests. This replaces an earlier "caps stay exact" decision;
  see [`database-throughput.md`](database-throughput.md) D1.

### 3.4 Proposed architecture

1. **Insert-only reply path.** `handleRegister` reads the post and the parent
   with plain `SELECT`s. It inserts the structure row, one count delta row,
   and the audit row. It updates no shared row.
2. **Count delta table.** Add `hub_post_count_deltas` (`post_id`,
   `parent_reply_id`, `reply_delta`, `child_delta`, `child_row_delta`) with
   no unique key. Every structure state change inserts one row in its own
   transaction: register, hide, unhide, author removal, post removal.
3. **Count worker.** Every few seconds, take a batch with
   `DELETE … RETURNING`. Sum it per post and per parent. Apply one `UPDATE`
   per row. Add only the positive part of `child_row_delta`, so the child row
   count never goes down (PST-RPL-014). Each delta applies once, so counts
   lag but do not drift.
4. **Narrow counter table.** Move `reply_count`, `quote_count`, and
   `repeat_count` to `hub_post_counters`. Quotes and repeats can use the same
   delta table with a `kind` column.
5. **Fanout progress table.** Move the cursor to `hub_post_fanouts`
   (`post_id`, `cursor`). Insert the row with the post. Delete it when fanout
   ends. The worker claims these rows and never locks `hub_posts`. This
   removes P1's double update and P3.
6. **No cap lock.** Remove `LockHubUserForPosting`. Count the user's posts
   or replies in the window, then insert, for PST-POS-003 and PST-RPL-001.
7. **Removal race.** Without the post lock, a reply can read `live`, then
   commit after the post is removed and cleaned up. Post cleanup
   (PST-RPL-013) then never tells that reply author's tenant, and the reply
   copy stays `live`. Start cleanup only after a delay longer than the
   database statement timeout. If the post row is already gone, the foreign
   key rejects the insert as not found.

Replies to one post then run in parallel. Each transaction locks only the
rows it inserts, so no lock cycle can form.

### 3.5 Rules to change in `agent-guides/posts.md`

| Rule | Change |
| --- | --- |
| PST-RPL-014 | Counts are applied by a worker and lag by seconds |
| PST-POS-003, PST-RPL-001 | Caps are counted without a lock and can overshoot |
| Replies section | A reply can land shortly after the owner closes replies |
| PST-RPL-013 | Cleanup starts after a delay longer than the statement timeout |

## 4. Open items

- The delay value for post cleanup. It depends on the statement timeout that
  `database-throughput.md` C2 sets.
- The count worker's batch size. Its interval keeps counts at most 1 minute
  late (`database-throughput.md` D2). Quotes and repeats move to the delta
  table in the same change (C4).
- A profiling run of `seed-content` at a higher rate after the change, to
  measure P6.
