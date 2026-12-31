package workers

import (
	"context"
	"fmt"

	"backend/internal/db/sqlc"
	"backend/internal/hubfollows"
	"backend/internal/shardtx"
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
	numbers, err := w.queries.ListExpiredPendingHubFollowShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with pending follows: %w", err)
	}
	err = eachCountryShard(ctx, numbers, maxHubPendingFollowBatches,
		func(number int32) (bool, error) {
			expired, err := w.queries.ListExpiredPendingHubFollows(ctx,
				sqlc.ListExpiredPendingHubFollowsParams{
					CountryShardID: number, PageLimit: hubPendingFollowBatchSize,
				})
			if err != nil {
				return false, fmt.Errorf("list pending Hub follows: %w", err)
			}
			for _, row := range expired {
				reaped, err := w.reapHubPendingFollow(ctx, number,
					hubfollows.PendingFollow{
						Follower: row.LocalHubUserDid, Followee: row.RemoteHubUserDid,
					})
				if err != nil {
					return false, fmt.Errorf("reap pending Hub follow: %w", err)
				}
				if reaped {
					total++
				}
			}
			return len(expired) >= hubPendingFollowBatchSize, nil
		})
	if total > 0 {
		w.log.Info("pending Hub follows reaped",
			"event", "hub_pending_follows_reaped", "count", total)
	}
	return err
}

func (w *Worker) reapHubPendingFollow(
	ctx context.Context, number int32, pending hubfollows.PendingFollow,
) (bool, error) {
	tx, err := shardtx.Begin(ctx, w.hubPostDB, number)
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
