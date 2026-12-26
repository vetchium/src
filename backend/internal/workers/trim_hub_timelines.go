package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"backend/internal/db/sqlc"
	"backend/internal/hubfollows"
	"backend/internal/shardtx"

	"github.com/jackc/pgx/v5/pgtype"
)

// hubTimelineReaderPage is how many over-limit readers one lookup returns.
const hubTimelineReaderPage = 100

// hubTimelineTrimBatch bounds the rows one commit deletes (PST-TL-008).
const hubTimelineTrimBatch = 1000

// trimStep deletes one batch of one table and returns the rows deleted.
// maxDrainBatches bounds the batches of one step of a run; a larger backlog
// completes over later runs.
const maxDrainBatches = 100

type trimStep struct {
	table string
	// shards lists the country_shards that have rows for run.
	shards func(context.Context) ([]int32, error)
	run    func(context.Context, *sqlc.Queries, int32) (int64, error)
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
	read := sqlc.New(w.hubPostDB)
	steps := []trimStep{
		{table: "hub_timeline_entries",
			shards: func(ctx context.Context) ([]int32, error) {
				return read.ListOldHubTimelineEntryShards(ctx, cutoffs.EntriesBefore)
			},
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.DeleteOldHubTimelineEntries(ctx,
					sqlc.DeleteOldHubTimelineEntriesParams{
						CountryShardID: number, Before: cutoffs.EntriesBefore,
						Batch: hubTimelineTrimBatch,
					})
			}},
		{table: "hub_timeline_entries", all: w.trimOverLimitTimelines},
		{table: "hub_follow_log",
			shards: func(ctx context.Context) ([]int32, error) {
				return read.ListOldHubFollowLogShards(ctx, cutoffs.FollowLogBefore)
			},
			run: func(ctx context.Context, q *sqlc.Queries, number int32) (int64, error) {
				return q.DeleteOldHubFollowLog(ctx,
					sqlc.DeleteOldHubFollowLogParams{
						CountryShardID: number, Before: cutoffs.FollowLogBefore,
						Batch: hubTimelineTrimBatch,
					})
			}},
	}
	var failures []error
	for _, step := range steps {
		var err error
		if step.all != nil {
			err = step.all(ctx)
		} else {
			var numbers []int32
			if numbers, err = step.shards(ctx); err == nil {
				err = eachCountryShard(ctx, numbers, maxDrainBatches,
					func(number int32) (bool, error) {
						count, err := w.trimHubTimelineBatch(ctx, step, number)
						return count >= hubTimelineTrimBatch, err
					})
			}
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("trim %s: %w", step.table, err))
		}
	}
	return errors.Join(failures...)
}

func (w *Worker) trimHubTimelineBatch(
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
	numbers, err := w.queries.ListOverLimitHubTimelineShards(
		ctx, hubfollows.MaxTimelineEntries)
	if err != nil {
		return fmt.Errorf("list country shards with long timelines: %w", err)
	}
	// Each number pages over its own readers.
	after := make(map[int32]pgtype.UUID, len(numbers))
	for _, number := range numbers {
		after[number] = pgtype.UUID{Valid: true}
	}
	return eachCountryShard(ctx, numbers, maxDrainBatches,
		func(number int32) (bool, error) {
			readers, err := w.queries.ListOverLimitHubTimelineReaders(ctx,
				sqlc.ListOverLimitHubTimelineReadersParams{
					CountryShardID: number, AfterReader: after[number],
					Keep: hubfollows.MaxTimelineEntries, PageLimit: hubTimelineReaderPage,
				})
			if err != nil {
				return false, fmt.Errorf("list over-limit timelines: %w", err)
			}
			for _, row := range readers {
				after[number] = row.ReaderHubUserDid
				if err := w.trimReaderTimeline(
					ctx, number, row.ReaderHubUserDid,
				); err != nil {
					return false, err
				}
			}
			return len(readers) >= hubTimelineReaderPage, nil
		})
}

func (w *Worker) trimReaderTimeline(
	ctx context.Context, number int32, reader pgtype.UUID,
) error {
	step := trimStep{table: "hub_timeline_entries",
		run: func(ctx context.Context, q *sqlc.Queries, _ int32) (int64, error) {
			return q.DeleteHubTimelineEntriesBeyondNewest(ctx,
				sqlc.DeleteHubTimelineEntriesBeyondNewestParams{
					ReaderHubUserDid: reader, Keep: hubfollows.MaxTimelineEntries,
					Batch: hubTimelineTrimBatch,
				})
		}}
	for range maxDrainBatches {
		count, err := w.trimHubTimelineBatch(ctx, step, number)
		if err != nil {
			return err
		}
		if count < hubTimelineTrimBatch {
			break
		}
	}
	return nil
}
