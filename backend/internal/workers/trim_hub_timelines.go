package workers

import (
	"context"
	"encoding/json"
	"fmt"

	"backend/internal/db/sqlc"
	"backend/internal/hubfollows"

	"github.com/jackc/pgx/v5/pgtype"
)

// hubTimelineReaderPage is how many over-limit readers one lookup returns.
const hubTimelineReaderPage = 100

// hubTimelineTrimBatch bounds the rows one commit deletes (PST-TL-008).
const hubTimelineTrimBatch = 1000

// trimStep deletes one batch of one table and returns the rows deleted.
type trimStep struct {
	table string
	run   func(context.Context, *sqlc.Queries) (int64, error)
	// all, when set, replaces the batch loop with its own.
	all func(context.Context) error
}

// trimHubTimelines deletes Timeline entries older than 90 days, each Timeline's
// entries beyond its newest 1,000, and follow log rows older than 24 hours
// (PST-TL-008, PST-FOL-013). Each commit deletes at most 1,000 rows of one
// table and writes one audit event.
func (w *Worker) trimHubTimelines(ctx context.Context) error {
	cutoffs, err := w.queries.GetHubTimelineCutoffs(ctx)
	if err != nil {
		return fmt.Errorf("read the timeline cutoffs: %w", err)
	}
	steps := []trimStep{
		{table: "hub_timeline_entries",
			run: func(ctx context.Context, q *sqlc.Queries) (int64, error) {
				return q.DeleteOldHubTimelineEntries(ctx, sqlc.DeleteOldHubTimelineEntriesParams{
					Before: cutoffs.EntriesBefore, Batch: hubTimelineTrimBatch,
				})
			}},
		{table: "hub_timeline_entries", all: w.trimOverLimitTimelines},
		{table: "hub_follow_log",
			run: func(ctx context.Context, q *sqlc.Queries) (int64, error) {
				return q.DeleteOldHubFollowLog(ctx, sqlc.DeleteOldHubFollowLogParams{
					Before: cutoffs.FollowLogBefore, Batch: hubTimelineTrimBatch,
				})
			}},
	}
	for _, step := range steps {
		if step.all != nil {
			if err := step.all(ctx); err != nil {
				return fmt.Errorf("trim %s: %w", step.table, err)
			}
			continue
		}
		for {
			count, err := w.trimHubTimelineBatch(ctx, step)
			if err != nil {
				return fmt.Errorf("trim %s: %w", step.table, err)
			}
			if count < hubTimelineTrimBatch {
				break
			}
		}
	}
	return nil
}

// trimHubTimelineBatch runs one batch of step and its audit event in one
// transaction. A batch that deletes nothing commits nothing.
func (w *Worker) trimHubTimelineBatch(ctx context.Context, step trimStep) (int64, error) {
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
		TenantID: w.tenantID, Action: "hub.timeline.trimmed",
		EntityType: "hub_post_table", EntityID: step.table, ActorType: "worker",
		ActorID: "workers", Source: "workers", Payload: payload,
	}); err != nil {
		return 0, err
	}
	return count, tx.Commit(ctx)
}

// trimOverLimitTimelines trims each Timeline with more than
// hubfollows.MaxTimelineEntries entries to its newest entries by (entry_at,
// post_id). One ordered pass over the list index finds the readers a page at
// a time, so a run costs a scan of the index and no per-reader probes.
func (w *Worker) trimOverLimitTimelines(ctx context.Context) error {
	after := pgtype.UUID{Valid: true}
	for {
		readers, err := w.queries.ListOverLimitHubTimelineReaders(ctx,
			sqlc.ListOverLimitHubTimelineReadersParams{
				AfterReader: after, Keep: hubfollows.MaxTimelineEntries,
				PageLimit: hubTimelineReaderPage,
			})
		if err != nil {
			return fmt.Errorf("list over-limit timelines: %w", err)
		}
		for _, reader := range readers {
			step := trimStep{table: "hub_timeline_entries",
				run: func(ctx context.Context, q *sqlc.Queries) (int64, error) {
					return q.DeleteHubTimelineEntriesBeyondNewest(ctx,
						sqlc.DeleteHubTimelineEntriesBeyondNewestParams{
							ReaderHubUserDid: reader, Keep: hubfollows.MaxTimelineEntries,
							Batch: hubTimelineTrimBatch,
						})
				}}
			for {
				count, err := w.trimHubTimelineBatch(ctx, step)
				if err != nil {
					return err
				}
				if count < hubTimelineTrimBatch {
					break
				}
			}
		}
		if len(readers) < hubTimelineReaderPage {
			return nil
		}
		after = readers[len(readers)-1]
	}
}
