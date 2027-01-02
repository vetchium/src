package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"backend/internal/db/sqlc"
	"backend/internal/shardtx"
)

// retentionBatch bounds the rows one commit deletes (D8).
const retentionBatch = 1000

// retentionAudit names the audit event of one retention job's commits.
type retentionAudit struct {
	action     string
	entityType string
}

type retainedTable struct {
	table string
	keep  float64
}

// retainedPartitions pairs each table partitioned by month with the retention
// that governs it.
func (w *Worker) retainedPartitions() []retainedTable {
	return []retainedTable{
		{"vetchium.audit_events", w.retention.AuditEvents.Seconds()},
		{"vetchium.federation_outbox_history",
			w.retention.FederationHistory.Seconds()},
	}
}

// dropExpiredPartitions drops each monthly partition whose whole range ended
// before the retention. The application role cannot delete these rows or run
// DDL, so the database function drops them and audits each drop.
func (w *Worker) dropExpiredPartitions(ctx context.Context) error {
	for _, retained := range w.retainedPartitions() {
		var dropped int32
		err := w.write(ctx, noAccountShard, func(q sqlc.Querier) (err error) {
			dropped, err = q.DropExpiredPartitions(ctx,
				sqlc.DropExpiredPartitionsParams{
					Parent: retained.table, RetentionSeconds: retained.keep,
					TenantID: w.tenantID,
				})
			return err
		})
		if err != nil {
			return fmt.Errorf("drop expired partitions of %s: %w", retained.table, err)
		}
		if dropped > 0 {
			w.log.Info("expired partitions dropped",
				"event", "expired_partitions_dropped",
				"table", retained.table, "count", dropped)
		}
	}
	return nil
}

// pruneFederationHistory deletes what the sender and receiver no longer need
// once the federation history retention passed: received-event receipts and
// watermarks, failed or stalled outbox rows, and resolved federation
// operations past their replay window. Each commit deletes at most 1,000
// rows of one table and writes one audit event.
func (w *Worker) pruneFederationHistory(ctx context.Context) error {
	keep := w.retention.FederationHistory.Seconds()
	read := sqlc.New(w.retentionDB)
	steps := []trimStep{
		{table: "federation_inbox",
			shards: func(ctx context.Context) ([]int32, error) {
				return read.ListExpiredFederationInboxShards(ctx, keep)
			},
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.DeleteExpiredFederationInbox(ctx,
					sqlc.DeleteExpiredFederationInboxParams{
						CountryShardID: number, RetentionSeconds: keep,
						Batch: retentionBatch,
					})
			}},
		{table: "federation_event_watermarks",
			shards: func(ctx context.Context) ([]int32, error) {
				return read.ListStaleFederationEventWatermarkShards(ctx, keep)
			},
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.DeleteStaleFederationEventWatermarks(ctx,
					sqlc.DeleteStaleFederationEventWatermarksParams{
						CountryShardID: number, RetentionSeconds: keep,
						Batch: retentionBatch,
					})
			}},
		{table: "federation_shard_event_watermarks",
			shards: func(ctx context.Context) ([]int32, error) {
				return read.ListStaleFederationShardEventWatermarkShards(ctx, keep)
			},
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.DeleteStaleFederationShardEventWatermarks(ctx,
					sqlc.DeleteStaleFederationShardEventWatermarksParams{
						CountryShardID: number, RetentionSeconds: keep,
						Batch: retentionBatch,
					})
			}},
		{table: "federation_outbox",
			shards: func(ctx context.Context) ([]int32, error) {
				return read.ListExpiredFederationOutboxShards(ctx, keep)
			},
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.DeleteExpiredFederationOutbox(ctx,
					sqlc.DeleteExpiredFederationOutboxParams{
						CountryShardID: number, RetentionSeconds: keep,
						Batch: retentionBatch,
					})
			}},
		{table: "federation_operations",
			shards: read.ListExpiredFederationOperationShards,
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.PruneExpiredFederationOperations(ctx,
					sqlc.PruneExpiredFederationOperationsParams{
						CountryShardID: number, Batch: retentionBatch,
					})
			}},
	}
	var failures []error
	for _, step := range steps {
		numbers, err := step.shards(ctx)
		if err == nil {
			err = eachCountryShard(ctx, numbers, drainShards,
				func(number int32) (bool, error) {
					count, err := w.pruneBatch(ctx, step, number, keep,
						retentionAudit{
							action:     "federation.history.pruned",
							entityType: "federation_table",
						})
					return count >= retentionBatch, err
				})
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("prune %s: %w", step.table, err))
		}
	}
	return errors.Join(failures...)
}

func (w *Worker) pruneBatch(
	ctx context.Context, step trimStep, number int32, keepSeconds float64,
	audit retentionAudit,
) (int64, error) {
	tx, err := shardtx.Begin(ctx, w.retentionDB, number)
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
		"retention_seconds": int64(keepSeconds),
	})
	if err != nil {
		return 0, err
	}
	if err := q.InsertHubPostAuditEvent(ctx, sqlc.InsertHubPostAuditEventParams{
		TenantID: w.tenantID, Action: audit.action,
		EntityType: audit.entityType, EntityID: step.table,
		ActorType: "worker", ActorID: "workers", Source: "workers",
		Payload: payload,
	}); err != nil {
		return 0, err
	}
	return count, tx.Commit(ctx)
}
