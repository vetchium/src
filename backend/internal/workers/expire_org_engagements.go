package workers

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/db/sqlc"
	"backend/internal/engagements"
	"backend/internal/shardtx"
)

const (
	engagementExpiryBatchSize  = 100
	maxEngagementExpiryBatches = 10
)

// expireOrgEngagements moves every proposal that waited past its deadline to
// expired (MKT-ENG table: 30 days pass). Each batch commits once: the lock,
// the guarded statement with its audit events, and the providers' projection
// events.
func (w *Worker) expireOrgEngagements(ctx context.Context) error {
	return errors.Join(w.expireDueEngagements(ctx), w.pruneActivityFacts(ctx))
}

func (w *Worker) expireDueEngagements(ctx context.Context) error {
	numbers, err := sqlc.New(w.engagementExpiryDB).ListDueOrgEngagementShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with due engagements: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxEngagementExpiryBatches,
		func(number int32) (bool, error) {
			expired, err := expireEngagementBatch(
				ctx, w.engagementExpiryDB, w.tenantID, number)
			if err != nil {
				return false, fmt.Errorf("expire Org engagements: %w", err)
			}
			if expired > 0 {
				w.log.Info("Org engagements expired", "count", expired)
			}
			return expired >= engagementExpiryBatchSize, nil
		})
}

func (w *Worker) pruneActivityFacts(ctx context.Context) error {
	numbers, err := w.queries.ListPrunableActivityFactShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with prunable facts: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxEngagementExpiryBatches,
		func(number int32) (bool, error) {
			var pruned int64
			if err := w.write(ctx, number, func(q sqlc.Querier) (err error) {
				pruned, err = q.PruneTerminalEngagementActivityFacts(ctx,
					sqlc.PruneTerminalEngagementActivityFactsParams{
						CountryShardID: number,
						BatchSize:      engagementExpiryBatchSize,
						TenantID:       w.tenantID,
					})
				return err
			}); err != nil {
				return false, fmt.Errorf(
					"prune terminal engagement activity facts: %w", err)
			}
			return pruned >= engagementExpiryBatchSize, nil
		})
}

func expireEngagementBatch(
	ctx context.Context, db *pgxpool.Pool, tenantID string, number int32,
) (int, error) {
	tx, err := shardtx.Begin(ctx, db, number)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	due, err := q.LockDueOrgEngagements(ctx, sqlc.LockDueOrgEngagementsParams{
		CountryShardID: number, BatchSize: engagementExpiryBatchSize,
	})
	if err != nil || len(due) == 0 {
		return 0, err
	}
	rows, err := q.ExpireOrgEngagements(ctx, sqlc.ExpireOrgEngagementsParams{
		EngagementIds: due, TenantID: tenantID,
	})
	if err != nil {
		return 0, err
	}
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, row := range rows {
		if row.AuditRows != int64(len(rows)) {
			return 0, fmt.Errorf("incomplete engagement expiry")
		}
		ids = append(ids, row.EngagementID)
	}
	if len(ids) != len(due) {
		return 0, fmt.Errorf("expired %d of %d locked engagements", len(ids), len(due))
	}
	if err := engagements.EnqueueChanges(ctx, q, ids); err != nil {
		return 0, err
	}
	return len(ids), tx.Commit(ctx)
}
