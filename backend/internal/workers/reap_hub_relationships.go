package workers

import (
	"context"
	"encoding/json"
	"fmt"

	"backend/internal/db/sqlc"
)

// hubRelationshipReapBatch bounds the rows one commit changes (PST-REL-015).
const hubRelationshipReapBatch = 1000

// reapHubRelationships removes what this tenant keeps about another user's
// follow and block state once the pair has been idle for 30 days
// (PST-REL-015): the copies that are not following, pending, or blocked by
// the other user, and the relationship rows that are not followers or blocks.
// A relationship row that ever held a block loses its handle and routing hint
// but keeps its DID and version. Each commit changes at most 1,000 rows of one
// table and writes one audit event.
func (w *Worker) reapHubRelationships(ctx context.Context) error {
	steps := []trimStep{
		{table: "hub_relationship_copies",
			run: func(ctx context.Context, q *sqlc.Queries) (int64, error) {
				return q.DeleteIdleHubRelationshipCopies(ctx, hubRelationshipReapBatch)
			}},
		{table: "hub_relationships",
			run: func(ctx context.Context, q *sqlc.Queries) (int64, error) {
				return q.DeleteIdleHubRelationships(ctx, hubRelationshipReapBatch)
			}},
		{table: "hub_relationships:scrub",
			run: func(ctx context.Context, q *sqlc.Queries) (int64, error) {
				return q.ScrubIdleHubRelationships(ctx, hubRelationshipReapBatch)
			}},
	}
	for _, step := range steps {
		for {
			count, err := w.reapHubRelationshipBatch(ctx, step)
			if err != nil {
				return fmt.Errorf("reap %s: %w", step.table, err)
			}
			if count < hubRelationshipReapBatch {
				break
			}
		}
	}
	return nil
}

// reapHubRelationshipBatch runs one batch of step and its audit event in one
// transaction. A batch that changes nothing commits nothing.
func (w *Worker) reapHubRelationshipBatch(
	ctx context.Context, step trimStep,
) (int64, error) {
	tx, err := w.hubPostDB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	count, err := step.run(ctx, q)
	if err != nil {
		return 0, err
	}
	if count == 0 {
		return 0, nil
	}
	payload, err := json.Marshal(map[string]any{
		"schema_version": 1, "table": step.table, "count": count,
	})
	if err != nil {
		return 0, err
	}
	if err := q.InsertHubPostAuditEvent(ctx, sqlc.InsertHubPostAuditEventParams{
		TenantID: w.tenantID, Action: "hub.relationship.reaped",
		EntityType: "hub_post_table", EntityID: step.table, ActorType: "worker",
		ActorID: "workers", Source: "workers", Payload: payload,
	}); err != nil {
		return 0, err
	}
	return count, tx.Commit(ctx)
}
