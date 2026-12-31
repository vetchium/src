package workers

import (
	"context"
	"fmt"

	"backend/internal/db/sqlc"
)

func (w *Worker) pruneAdminSessions(ctx context.Context) error {
	var deleted int64
	err := w.write(ctx, noAccountShard, func(q sqlc.Querier) (err error) {
		deleted, err = q.PruneExpiredAdminSessions(ctx, w.tenantID)
		return err
	})
	if err != nil {
		return fmt.Errorf("delete expired admin sessions: %w", err)
	}
	if deleted > 0 {
		w.log.Info("expired admin sessions deleted", "count", deleted)
	}
	return nil
}
