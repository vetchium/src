package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"backend/internal/db/sqlc"
	"backend/internal/federation/events"
	"backend/internal/hubfollows"
	"backend/internal/shardtx"
)

const (
	// hubFanOutOldestPosts and hubFanOutNewestPosts bound the posts one
	// commit claims: the oldest pending posts, so none waits forever, and the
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
// makes one commit. Each commit claims at most 100 posts.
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

func (w *Worker) fanOutHubPostPage(
	ctx context.Context, number int32,
) (bool, error) {
	tx, err := shardtx.Begin(ctx, w.hubPostDB, number)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	posts, err := q.ListHubPostsToFanOut(ctx, sqlc.ListHubPostsToFanOutParams{
		CountryShardID: number,
		OldestLimit:    hubFanOutOldestPosts, NewestLimit: hubFanOutNewestPosts,
	})
	if err != nil {
		return false, err
	}
	if len(posts) == 0 {
		return false, nil
	}
	postIDs := make([]string, len(posts))
	numberCounts := make([]int, len(posts))
	var outgoing []events.Outgoing
	for index, post := range posts {
		postIDs[index] = post.PostID
		if post.State != sqlc.VetchiumHubPostStateLive {
			continue
		}
		numbers, err := q.ListHubFollowerShards(ctx, post.AuthorHubUserDid)
		if err != nil {
			return false, err
		}
		numberCounts[index] = len(numbers)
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
		outgoing = append(outgoing,
			hubfollows.TimelinePostEvents(timelinePost, numbers)...)
	}
	if err := events.EnqueueAll(ctx, q, outgoing); err != nil {
		return false, err
	}
	if _, err := q.DeleteHubPostFanouts(ctx, postIDs); err != nil {
		return false, err
	}
	for index, post := range posts {
		payload, err := json.Marshal(map[string]any{
			"schema_version": 2, "count": numberCounts[index],
		})
		if err != nil {
			return false, err
		}
		if err := q.InsertHubPostAuditEvent(ctx, sqlc.InsertHubPostAuditEventParams{
			TenantID: w.tenantID, Action: "hub.post.fanned-out",
			EntityType: "hub_post", EntityID: post.PostID, ActorType: "worker",
			ActorID: "workers", SubjectHubUserDid: post.AuthorHubUserDid,
			Source: "workers", Payload: payload,
		}); err != nil {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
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
