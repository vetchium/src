package workers

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/hubfollows"
)

const (
	// hubFanOutFollowersPerCommit bounds the events one commit enqueues
	// (PST-TL-003).
	hubFanOutFollowersPerCommit = 1000
	// hubFanOutCommitsPerRun bounds one run, so a large account does not
	// hold the job past its next tick.
	hubFanOutCommitsPerRun = 200
)

// fanOutHubPosts sends hub-timeline-post-added for each new live post or
// quote to the author's followers (PST-TL-003). Each commit handles one post
// and at most 1,000 followers after the post's cursor, so a crash resumes at
// the next page.
func (w *Worker) fanOutHubPosts(ctx context.Context) error {
	for range hubFanOutCommitsPerRun {
		found, err := w.fanOutHubPostPage(ctx)
		if err != nil {
			return fmt.Errorf("fan out Hub post: %w", err)
		}
		if !found {
			return nil
		}
	}
	return nil
}

// fanOutHubPostPage runs one commit for the oldest pending post and reports
// whether there was one. The post is claimed under the commit, so two
// workers never enqueue the same page.
func (w *Worker) fanOutHubPostPage(ctx context.Context) (bool, error) {
	tx, err := w.hubPostDB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	posts, err := q.ListHubPostsToFanOut(ctx, 1)
	if err != nil {
		return false, err
	}
	if len(posts) == 0 {
		return false, nil
	}
	post := posts[0]
	var followers []sqlc.ListHubFollowersAfterRow
	if post.State == sqlc.VetchiumHubPostStateLive {
		followers, err = q.ListHubFollowersAfter(ctx, sqlc.ListHubFollowersAfterParams{
			LocalHubUserDid: post.AuthorHubUserDid, AfterHubUserDid: post.FanoutCursor,
			PageLimit: hubFanOutFollowersPerCommit,
		})
		if err != nil {
			return false, err
		}
	}
	if len(followers) > 0 {
		dids := make([]pgtype.UUID, len(followers))
		for index, follower := range followers {
			dids[index] = follower.RemoteHubUserDid
		}
		if err := hubfollows.EnqueueTimelinePost(ctx, q, hubfollows.TimelinePost{
			PostID: post.PostID, Version: post.Version, CreatedAt: post.CreatedAt.Time,
			Author: hubfollows.User{
				DID: post.AuthorHubUserDid, Handle: post.AuthorHandle, TenantID: w.tenantID,
			},
		}, dids); err != nil {
			return false, err
		}
		if err := q.SetHubPostFanoutCursor(ctx, sqlc.SetHubPostFanoutCursorParams{
			PostID: post.PostID, FanoutCursor: dids[len(dids)-1],
		}); err != nil {
			return false, err
		}
	}
	done := len(followers) < hubFanOutFollowersPerCommit
	if done {
		if err := q.MarkHubPostFanoutDone(ctx, post.PostID); err != nil {
			return false, err
		}
	}
	payload, err := json.Marshal(map[string]any{
		"schema_version": 1, "count": len(followers), "done": done,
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
	return true, tx.Commit(ctx)
}
