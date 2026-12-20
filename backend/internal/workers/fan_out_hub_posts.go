package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/hubfollows"
)

const (
	// hubFanOutEventsPerCommit bounds the events one commit enqueues
	// (PST-TL-003).
	hubFanOutEventsPerCommit = 1000
	// hubFanOutOldestPosts and hubFanOutNewestPosts bound the posts one
	// commit claims: the oldest pending posts, so none waits forever, and the
	// newest pending posts, so one account's backlog cannot hold back the
	// posts of other authors. Each post gets an equal share of the events, so
	// a few small posts finish in one commit.
	hubFanOutOldestPosts = 50
	hubFanOutNewestPosts = 50
	// hubFanOutDefaultBudget is the time one run keeps committing when the
	// worker has no configured budget; a run stays below its timer tick.
	hubFanOutDefaultBudget = 45 * time.Second
)

// fanOutBudget is the time one run may spend before its next tick: three
// quarters of the timer, so a run never overlaps the next one.
func fanOutBudget(timer time.Duration) time.Duration {
	return timer * 3 / 4
}

// fanOutHubPosts sends hub-timeline-post-added for each new live post,
// quote, or Repeat to the author's followers (PST-TL-003). It keeps
// committing while posts are pending and its time budget lasts, and always
// makes one commit.
// Each commit shares at most 1,000 events among the oldest and the newest
// pending posts, so a crash resumes at each post's cursor.
func (w *Worker) fanOutHubPosts(ctx context.Context) error {
	budget := w.fanOutBudget
	if budget <= 0 {
		budget = hubFanOutDefaultBudget
	}
	deadline := time.Now().Add(budget)
	for {
		found, err := w.fanOutHubPostPage(ctx)
		if err != nil {
			return fmt.Errorf("fan out Hub post: %w", err)
		}
		if !found || !time.Now().Before(deadline) {
			return nil
		}
	}
}

// fanOutProgress is one claimed post and the followers chosen for it in the
// current commit.
type fanOutProgress struct {
	post      sqlc.ListHubPostsToFanOutRow
	cursor    pgtype.UUID
	followers []pgtype.UUID
	done      bool
}

// fanOutHubPostPage runs one commit for the oldest and the newest pending
// posts and reports whether there were any. The progress rows are claimed
// under the commit, so two workers never enqueue the same page; hub_posts is
// read without a lock.
//
// The commit splits its 1,000 events evenly among the posts. A post that
// needs fewer leaves its share to the others, so a large post gets the rest of
// the commit and never starves a newer small post.
func (w *Worker) fanOutHubPostPage(ctx context.Context) (bool, error) {
	tx, err := w.hubPostDB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	posts, err := q.ListHubPostsToFanOut(ctx, sqlc.ListHubPostsToFanOutParams{
		OldestLimit: hubFanOutOldestPosts, NewestLimit: hubFanOutNewestPosts,
	})
	if err != nil {
		return false, err
	}
	if len(posts) == 0 {
		return false, nil
	}
	work := make([]*fanOutProgress, len(posts))
	active := []*fanOutProgress{}
	for index, post := range posts {
		work[index] = &fanOutProgress{post: post, cursor: post.FanoutCursor}
		if post.State == sqlc.VetchiumHubPostStateLive {
			active = append(active, work[index])
		} else {
			work[index].done = true
		}
	}
	remaining := hubFanOutEventsPerCommit
	for remaining > 0 && len(active) > 0 {
		active = active[:min(len(active), remaining)]
		quota := remaining / len(active)
		still := active[:0]
		for _, item := range active {
			followers, err := q.ListHubFollowersAfter(ctx, sqlc.ListHubFollowersAfterParams{
				LocalHubUserDid: item.post.AuthorHubUserDid,
				AfterHubUserDid: item.cursor, PageLimit: int32(quota),
			})
			if err != nil {
				return false, err
			}
			for _, follower := range followers {
				item.followers = append(item.followers, follower.RemoteHubUserDid)
			}
			if len(followers) > 0 {
				item.cursor = followers[len(followers)-1].RemoteHubUserDid
			}
			remaining -= len(followers)
			if len(followers) < quota {
				item.done = true
			} else {
				still = append(still, item)
			}
		}
		active = still
	}
	for _, item := range work {
		if err := w.commitFanOutPost(ctx, q, item); err != nil {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
}

func (w *Worker) commitFanOutPost(
	ctx context.Context, q *sqlc.Queries, item *fanOutProgress,
) error {
	post := item.post
	if len(item.followers) == 0 && !item.done {
		// The commit had no share left for this post.
		return nil
	}
	if len(item.followers) > 0 {
		timelinePost := hubfollows.TimelinePost{
			PostID: post.PostID, Version: post.Version, CreatedAt: post.CreatedAt.Time,
			Author: hubfollows.User{
				DID: post.AuthorHubUserDid, Handle: post.AuthorHandle, TenantID: w.tenantID,
			},
		}
		if post.Kind == sqlc.VetchiumHubPostKindRepeat {
			// A Repeat's quote target columns name the original and its
			// owner (PST-RPT-009).
			timelinePost.RepeatOf = &hubfollows.RepeatOf{
				Owner: hubfollows.User{
					DID: post.QuoteOwnerDid, Handle: post.QuoteOwnerAddress.String,
					TenantID: post.QuoteOwnerTenantID.String,
				},
				PostID: post.QuoteTargetID.String,
			}
		}
		if err := hubfollows.EnqueueTimelinePost(ctx, q, timelinePost, item.followers); err != nil {
			return err
		}
		if !item.done {
			if err := q.SetHubPostFanoutCursor(ctx, sqlc.SetHubPostFanoutCursorParams{
				PostID: post.PostID, FanoutCursor: item.cursor,
			}); err != nil {
				return err
			}
		}
	}
	if item.done {
		// Only the progress row changes; the post row is never written.
		if err := q.MarkHubPostFanoutDone(ctx, post.PostID); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(map[string]any{
		"schema_version": 1, "count": len(item.followers), "done": item.done,
	})
	if err != nil {
		return err
	}
	return q.InsertHubPostAuditEvent(ctx, sqlc.InsertHubPostAuditEventParams{
		TenantID: w.tenantID, Action: "hub.post.fanned-out",
		EntityType: "hub_post", EntityID: post.PostID, ActorType: "worker",
		ActorID: "workers", SubjectHubUserDid: post.AuthorHubUserDid,
		Source: "workers", Payload: payload,
	})
}
