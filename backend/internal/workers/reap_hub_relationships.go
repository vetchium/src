package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"backend/internal/db/sqlc"
	"backend/internal/shardtx"
)

// hubRelationshipReapBatch bounds the rows one commit changes (PST-REL-015).
const hubRelationshipReapBatch = 1000

// reapHubRelationships removes what this tenant keeps about another user's
// follow and block state once the pair has been idle for 30 days
// (PST-REL-015): the copies that are not following, pending, or blocked by
// the other user are deleted. The relationship rows that are not followers or
// blocks lose their handle and routing hint but keep their DID, version, and
// follower_seq, which the other tenant's event watermarks outlive. Each commit
// changes at most 1,000 rows of one table and writes one audit event.
func (w *Worker) reapHubRelationships(ctx context.Context) error {
	read := sqlc.New(w.hubPostDB)
	steps := []trimStep{
		{table: "hub_relationship_copies",
			shards: read.ListIdleHubRelationshipCopyShards,
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.DeleteIdleHubRelationshipCopies(ctx,
					sqlc.DeleteIdleHubRelationshipCopiesParams{
						CountryShardID: number, Batch: hubRelationshipReapBatch,
					})
			}},
		{table: "hub_relationships:scrub",
			shards: read.ListIdleHubRelationshipShards,
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.ScrubIdleHubRelationships(ctx,
					sqlc.ScrubIdleHubRelationshipsParams{
						CountryShardID: number, Batch: hubRelationshipReapBatch,
					})
			}},
	}
	var failures []error
	for _, step := range steps {
		numbers, err := step.shards(ctx)
		if err == nil {
			err = eachCountryShard(ctx, numbers, maxDrainBatches,
				func(number int32) (bool, error) {
					count, err := w.reapHubRelationshipBatch(ctx, step, number)
					return count >= hubRelationshipReapBatch, err
				})
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("reap %s: %w", step.table, err))
		}
	}
	return errors.Join(failures...)
}

// reapHubRelationshipBatch runs one batch of step and its audit event in one
// transaction. A batch that changes nothing commits nothing.
func (w *Worker) reapHubRelationshipBatch(
	ctx context.Context, step trimStep, number int32,
) (int64, error) {
	tx, err := shardtx.Begin(ctx, w.hubPostDB, number)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	count, err := step.run(ctx, q, number)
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
