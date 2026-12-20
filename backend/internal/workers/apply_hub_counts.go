package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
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
	for {
		full, err := w.applyHubCountsBatch(ctx)
		if err != nil {
			return fmt.Errorf("apply Hub counts: %w", err)
		}
		if !full || !time.Now().Before(deadline) {
			return nil
		}
	}
}

// applyHubCountsBatch takes one bounded batch of each delta table, applies
// the sums, and audits the whole batch with one event, in one transaction. It
// reports whether either batch was full. A fixed transaction advisory lock
// admits one worker at a time. A rolled-back commit leaves the
// deltas in place, so each delta applies exactly once.
func (w *Worker) applyHubCountsBatch(ctx context.Context) (bool, error) {
	tx, err := w.hubPostDB.Begin(ctx)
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
	posts, err := q.ApplyHubPostCountDeltas(ctx, hubCountDeltasPerCommit)
	if err != nil {
		return false, err
	}
	users, err := q.ApplyHubUserCountDeltas(ctx, hubCountDeltasPerCommit)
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
