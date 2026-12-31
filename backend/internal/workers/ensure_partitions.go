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

// partitionMonthsAhead keeps three months of partitions ready, so a missed
// day or week of the job never matters.
const partitionMonthsAhead = 3

// ensurePartitions creates the current and the next three months' partitions
// of every table partitioned by month. The application role has no DDL
// rights, so the database function does it as the table owner. Rows in a
// default partition mean a monthly partition was missing when they were
// written; they are logged at error because retention never drops them and
// the database function skips the month they belong to.
func (w *Worker) ensurePartitions(ctx context.Context) error {
	for _, table := range monthlyPartitioned {
		var created int32
		err := w.write(ctx, noAccountShard, func(q sqlc.Querier) (err error) {
			created, err = q.EnsureMonthlyPartitions(ctx,
				sqlc.EnsureMonthlyPartitionsParams{
					Parent: table, MonthsAhead: partitionMonthsAhead,
				})
			return err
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
	rows, err := w.queries.CountDefaultPartitionRows(ctx)
	if err != nil {
		return fmt.Errorf("count default partition rows: %w", err)
	}
	for table, count := range map[string]int32{
		"vetchium.audit_events":              rows.AuditEvents,
		"vetchium.federation_outbox_history": rows.FederationOutboxHistory,
	} {
		if count > 0 {
			w.log.Error("rows in a default partition",
				"event", "default_partition_rows",
				"table", table, "rows", count)
		}
	}
	return nil
}
