package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"backend/internal/db/sqlc"
	"backend/internal/federation/events"
	"backend/internal/hubfollows"
	"backend/internal/shardtx"
)

const (
	// hubFanOutOldestPosts and hubFanOutNewestPosts bound the posts of one
	// page: the oldest pending posts, so none waits forever, and the
	// newest pending posts, so one account's backlog cannot hold back the
	// posts of other authors.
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

// fanOutHubPosts adds each new live post, quote, or Repeat to the Timelines of
// the readers who have the author's number, and sends hub-timeline-post-added
// to each other number that has followers of the author (PST-TL-003). It keeps
// committing while posts are pending and its time budget lasts, and always
// makes one page. A page is at most 100 posts, each in a commit of its own.
func (w *Worker) fanOutHubPosts(ctx context.Context) error {
	budget := w.fanOutBudget
	if budget <= 0 {
		budget = hubFanOutDefaultBudget
	}
	deadline := time.Now().Add(budget)
	numbers, err := sqlc.New(w.hubPostDB).ListHubPostFanoutShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with posts to fan out: %w", err)
	}
	return eachCountryShard(ctx, numbers, math.MaxInt32,
		func(number int32) (bool, error) {
			found, err := w.fanOutHubPostPage(ctx, number)
			if err != nil {
				return false, fmt.Errorf("fan out Hub post: %w", err)
			}
			return found && time.Now().Before(deadline), nil
		})
}

// fanOutHubPostPage reports whether it finished a post. A failing post stays
// pending and does not stop the rest of the page. The budget is not checked
// inside a page, so the newest posts of a page are never left behind its
// oldest.
func (w *Worker) fanOutHubPostPage(
	ctx context.Context, number int32,
) (bool, error) {
	candidates, err := shardtx.Statement(ctx, w.hubPostDB, number,
		func(q *sqlc.Queries) ([]sqlc.ListHubPostsToFanOutRow, error) {
			return q.ListHubPostsToFanOut(ctx, sqlc.ListHubPostsToFanOutParams{
				CountryShardID: number,
				OldestLimit:    hubFanOutOldestPosts,
				NewestLimit:    hubFanOutNewestPosts,
			})
		})
	if err != nil {
		return false, err
	}
	finished := false
	var failures []error
	for _, candidate := range candidates {
		done, err := w.fanOutHubPost(ctx, number, candidate.PostID)
		finished = finished || done
		if err != nil {
			failures = append(failures,
				fmt.Errorf("post %s: %w", candidate.PostID, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	return finished, errors.Join(failures...)
}

// fanOutHubPost commits one post's entries, events, progress row, and audit
// event together. One post per transaction keeps the share locks on copies
// short and ordered before the entries, as in settle, so it cannot deadlock
// with an unfollow or block.
func (w *Worker) fanOutHubPost(
	ctx context.Context, number int32, postID string,
) (bool, error) {
	tx, err := shardtx.Begin(ctx, w.hubPostDB, number)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	claimed, err := q.ClaimHubPostFanout(ctx, sqlc.ClaimHubPostFanoutParams{
		PostID: postID, CountryShardID: number,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	post := sqlc.ListHubPostsToFanOutRow(claimed)
	followers := 0
	// An unpublished Article and a hidden post still reach the followers, so
	// that a later publish or restore shows them (ART-PUB-007, MOD-PST-001).
	// No entry or event holds words, and the read leaves the post out.
	switch post.State {
	case sqlc.VetchiumHubPostStateLive,
		sqlc.VetchiumHubPostStateUnpublished,
		sqlc.VetchiumHubPostStateHidden:
		numbers, err := q.ListHubFollowerShards(ctx, post.AuthorHubUserDid)
		if err != nil {
			return false, err
		}
		followers = len(numbers)
		timelinePost := timelinePost(number, post)
		// The author's own number needs no event. It is written even before it
		// has a follower: a pending copy may already be there (PST-TL-005).
		if err := hubfollows.AddTimelineEntries(
			ctx, q, number, timelinePost,
		); err != nil {
			return false, err
		}
		numbers = slices.DeleteFunc(numbers, func(follower int32) bool {
			return follower == number
		})
		if err := events.EnqueueAll(ctx, q,
			hubfollows.TimelinePostEvents(timelinePost, numbers)); err != nil {
			return false, err
		}
	}
	if _, err := q.DeleteHubPostFanouts(ctx, []string{postID}); err != nil {
		return false, err
	}
	payload, err := json.Marshal(map[string]any{
		"schema_version": 2, "count": followers,
	})
	if err != nil {
		return false, err
	}
	if err := q.InsertHubPostAuditEvent(ctx, sqlc.InsertHubPostAuditEventParams{
		TenantID: w.tenantID, Action: "hub.post.fanned-out",
		EntityType: "hub_post", EntityID: postID, ActorType: "worker",
		ActorID: "workers", SubjectHubUserDid: post.AuthorHubUserDid,
		Source: "workers", Payload: payload,
	}); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// timelinePost shapes a post of number, which is its author's number.
func timelinePost(
	number int32, post sqlc.ListHubPostsToFanOutRow,
) hubfollows.TimelinePost {
	timelinePost := hubfollows.TimelinePost{
		PostID: post.PostID, Version: post.Version, CreatedAt: post.CreatedAt.Time,
		Author: hubfollows.User{
			DID: post.AuthorHubUserDid, Handle: post.AuthorHandle,
			CountryShardID: number,
		},
	}
	if post.Kind == sqlc.VetchiumHubPostKindRepeat {
		// A Repeat's quote target columns name the original and its owner
		// (PST-RPT-009).
		timelinePost.RepeatOf = &hubfollows.RepeatOf{
			Owner: hubfollows.User{
				DID: post.QuoteOwnerDid, Handle: post.QuoteOwnerAddress.String,
				CountryShardID: post.QuoteOwnerCountryShardID.Int32,
			},
			PostID: post.QuoteTargetID.String,
		}
	}
	return timelinePost
}
