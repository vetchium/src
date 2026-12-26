package workers

import (
	"context"
	"fmt"

	"backend/internal/db/sqlc"
)

const openingExpiryBatchSize = 100
const maxOpeningExpiryBatches = 10

type openingExpiryQueries interface {
	ListExpiredOrgOpeningShards(context.Context) ([]int32, error)
	ExpireOrgOpenings(context.Context, sqlc.ExpireOrgOpeningsParams) (
		sqlc.ExpireOrgOpeningsRow, error,
	)
}

func (w *Worker) expireOrgOpenings(ctx context.Context) error {
	numbers, err := w.openingExpiryQueries.ListExpiredOrgOpeningShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with expired Org Openings: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxOpeningExpiryBatches,
		func(number int32) (bool, error) {
			var row sqlc.ExpireOrgOpeningsRow
			if err := w.openingExpiryWrite(ctx, number,
				func(q openingExpiryQueries) (err error) {
					row, err = q.ExpireOrgOpenings(ctx,
						sqlc.ExpireOrgOpeningsParams{
							CountryShardID: number, TenantID: w.tenantID,
						})
					return err
				}); err != nil {
				return false, fmt.Errorf("expire Org Openings: %w", err)
			}
			if row.ExpiredCount > 0 {
				w.log.Info("Org Openings expired", "count", row.ExpiredCount)
			}
			return row.ExpiredCount >= openingExpiryBatchSize, nil
		})
}
