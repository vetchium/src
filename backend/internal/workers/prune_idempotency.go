package workers

import (
	"context"
	"fmt"

	"backend/internal/db/sqlc"
)

func (w *Worker) pruneIdempotency(ctx context.Context) error {
	numbers, err := w.queries.ListExpiredIdempotencyShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with expired idempotency rows: %w", err)
	}
	// One batch for each number; a backlog completes over later runs.
	return eachCountryShard(ctx, numbers, len(numbers),
		func(number int32) (bool, error) {
			var count int64
			if err := w.write(ctx, number, func(q sqlc.Querier) (err error) {
				count, err = q.PruneExpiredIdempotency(ctx, number)
				return err
			}); err != nil {
				return false, fmt.Errorf("prune expired idempotency rows: %w", err)
			}
			if count > 0 {
				w.log.Info("expired idempotency rows deleted", "count", count)
			}
			return false, nil
		})
}
