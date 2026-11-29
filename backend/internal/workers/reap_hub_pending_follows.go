package workers

import (
	"context"
	"fmt"

	"backend/internal/db/sqlc"
	"backend/internal/hubfollows"
)

const (
	hubPendingFollowBatchSize  = 100
	maxHubPendingFollowBatches = 10
)

// reapHubPendingFollows ends follow copies still pending after the follow
// command's 30-day operation life, as an unfollow does (PST-FOL-014). Each
// copy commits on its own with its audit event and hub-follow-ended event.
func (w *Worker) reapHubPendingFollows(ctx context.Context) error {
	total := 0
	for range maxHubPendingFollowBatches {
		expired, err := w.queries.ListExpiredPendingHubFollows(ctx, hubPendingFollowBatchSize)
		if err != nil {
			return fmt.Errorf("list pending Hub follows: %w", err)
		}
		for _, row := range expired {
			reaped, err := w.reapHubPendingFollow(ctx, hubfollows.PendingFollow{
				Follower: row.LocalHubUserDid, Followee: row.RemoteHubUserDid,
			})
			if err != nil {
				return fmt.Errorf("reap pending Hub follow: %w", err)
			}
			if reaped {
				total++
			}
		}
		if len(expired) < hubPendingFollowBatchSize {
			break
		}
	}
	if total > 0 {
		w.log.Info("pending Hub follows reaped",
			"event", "hub_pending_follows_reaped", "count", total)
	}
	return nil
}

func (w *Worker) reapHubPendingFollow(
	ctx context.Context, pending hubfollows.PendingFollow,
) (bool, error) {
	tx, err := w.hubPostDB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	reaped, err := hubfollows.ExpirePendingFollow(ctx, sqlc.New(tx), w.tenantID, pending)
	if err != nil || !reaped {
		return false, err
	}
	return true, tx.Commit(ctx)
}
