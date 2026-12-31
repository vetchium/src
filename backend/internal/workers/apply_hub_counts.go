package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/shardtx"
)

const (
	// hubCountDeltasPerCommit bounds the delta rows of each table that one
	// commit applies (PST-RPL-014). A run keeps committing while a batch is
	// full, so a burst of deltas drains within the run.
	hubCountDeltasPerCommit = 5000
	// hubCountDefaultBudget is the time one run keeps committing when the
	// worker has no configured budget.
	hubCountDefaultBudget = 10 * time.Second
)

// applyHubCounts applies the count deltas that replies, hides, quotes,
// Repeats, and follows left (PST-RPL-014, PST-FOL-010). It keeps committing
// while a batch is full and its time budget lasts, and always makes one
// commit.
func (w *Worker) applyHubCounts(ctx context.Context) error {
	budget := w.countBudget
	if budget <= 0 {
		budget = hubCountDefaultBudget
	}
	deadline := time.Now().Add(budget)
	numbers, err := sqlc.New(w.hubPostDB).ListHubCountDeltaShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with count deltas: %w", err)
	}
	return eachCountryShard(ctx, numbers, math.MaxInt32,
		func(number int32) (bool, error) {
			full, err := w.applyHubCountsBatch(ctx, number)
			if err != nil {
				return false, fmt.Errorf("apply Hub counts: %w", err)
			}
			return full && time.Now().Before(deadline), nil
		})
}

func (w *Worker) applyHubCountsBatch(
	ctx context.Context, number int32,
) (bool, error) {
	tx, err := shardtx.Begin(ctx, w.hubPostDB, number)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	// Another worker (a deploy overlap) holds the lock: skip this run, whose
	// deltas that worker applies.
	locked, err := q.TryLockHubCountApplication(ctx)
	if err != nil || !locked {
		return false, err
	}
	posts, err := q.ApplyHubPostCountDeltas(ctx, sqlc.ApplyHubPostCountDeltasParams{
		CountryShardID: number, Batch: hubCountDeltasPerCommit,
	})
	if err != nil {
		return false, err
	}
	users, err := q.ApplyHubUserCountDeltas(ctx, sqlc.ApplyHubUserCountDeltasParams{
		CountryShardID: number, Batch: hubCountDeltasPerCommit,
	})
	if err != nil {
		return false, err
	}
	if posts.DeltaRows == 0 && users.DeltaRows == 0 {
		return false, nil
	}
	operationID, err := dbvalue.NewUUID()
	if err != nil {
		return false, err
	}
	payload, err := json.Marshal(map[string]any{
		"schema_version": 1, "post_delta_rows": posts.DeltaRows,
		"post_rows": posts.PostRows, "parent_reply_rows": posts.ParentRows,
		"user_delta_rows": users.DeltaRows, "user_rows": users.UserRows,
	})
	if err != nil {
		return false, err
	}
	key := dbvalue.FormatUUID(operationID)
	if err := q.InsertHubPostAuditEvent(ctx, sqlc.InsertHubPostAuditEventParams{
		TenantID: w.tenantID, Action: "hub.counts.applied",
		EntityType: "hub_counts", EntityID: key, ActorType: "worker",
		ActorID: "workers", Source: "workers",
		IdempotencyKey: dbvalue.Text(key), Payload: payload,
	}); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return posts.DeltaRows == hubCountDeltasPerCommit ||
		users.DeltaRows == hubCountDeltasPerCommit, nil
}
