package workers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"backend/internal/db/sqlc"
)

// purgeModerationRecords deletes the cases that retention no longer keeps,
// with their reports and decisions, and the counts of sent reports past the
// daily cap's window (MOD-RET-001). Each commit deletes at most
// retentionBatch rows of one table and writes one audit event.
func (w *Worker) purgeModerationRecords(ctx context.Context) error {
	keep := w.retention.ModerationRecords.Seconds()
	read := sqlc.New(w.retentionDB)
	steps := []struct {
		trimStep
		keepSeconds float64
	}{
		{keepSeconds: keep, trimStep: trimStep{table: "moderation_cases",
			shards: func(ctx context.Context) ([]int32, error) {
				return read.ListPurgeableModerationCaseShards(ctx, keep)
			},
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.PurgeModerationCases(ctx,
					sqlc.PurgeModerationCasesParams{
						CountryShardID: number, RetentionSeconds: keep,
						Batch: retentionBatch,
					})
			}}},
		// The queries fix the age: the window of the daily report cap.
		{keepSeconds: (24 * time.Hour).Seconds(), trimStep: trimStep{
			table:  "hub_sent_reports",
			shards: read.ListExpiredHubSentReportShards,
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.PurgeExpiredHubSentReports(ctx,
					sqlc.PurgeExpiredHubSentReportsParams{
						CountryShardID: number, Batch: retentionBatch,
					})
			}}},
	}
	var failures []error
	for _, step := range steps {
		numbers, err := step.shards(ctx)
		if err == nil {
			err = eachCountryShard(ctx, numbers, drainShards,
				func(number int32) (bool, error) {
					count, err := w.pruneBatch(ctx, step.trimStep, number,
						step.keepSeconds, retentionAudit{
							action:     "moderation.records.purged",
							entityType: "moderation_table",
						})
					return count >= retentionBatch, err
				})
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("purge %s: %w", step.table, err))
		}
	}
	return errors.Join(failures...)
}
