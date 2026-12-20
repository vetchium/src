package workers

import (
	"context"
	"fmt"

	"backend/internal/db/sqlc"
)

// monthlyPartitioned lists the tables partitioned by month, which the
// database function vetchium.ensure_monthly_partitions allows.
var monthlyPartitioned = []string{
	"vetchium.federation_outbox_history", "vetchium.audit_events",
}

// partitionMonthsAhead keeps the next month's partition ready for a month of
// missed runs.
const partitionMonthsAhead = 1

// ensurePartitions creates the current and next months' partitions of every
// table partitioned by month. The application role has no DDL rights, so the
// database function does it as the table owner.
func (w *Worker) ensurePartitions(ctx context.Context) error {
	for _, table := range monthlyPartitioned {
		created, err := w.queries.EnsureMonthlyPartitions(ctx,
			sqlc.EnsureMonthlyPartitionsParams{
				Parent: table, MonthsAhead: partitionMonthsAhead,
			})
		if err != nil {
			return fmt.Errorf("ensure partitions of %s: %w", table, err)
		}
		if created > 0 {
			w.log.Info("monthly partitions created",
				"event", "monthly_partitions_created",
				"table", table, "count", created)
		}
	}
	return nil
}
