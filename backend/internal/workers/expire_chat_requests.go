package workers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/agencycontacts"
	"backend/internal/db/sqlc"
	"backend/internal/shardtx"
)

const (
	chatRequestExpiryBatchSize  = 100
	maxChatRequestExpiryBatches = 10
	// chatRequestLifetime is how long a request waits for an answer
	// (MKT-REQ-009).
	chatRequestLifetime = 14 * 24 * time.Hour
)

// contactChange is a Contact whose pointer an expiry or a lifted block
// changed.
type contactChange struct {
	orgDID, hubDID pgtype.UUID
}

// expireChatRequests expires requests left unanswered past their lifetime
// with no block (MKT-REQ-009), clears `sender` blocks that have lifted
// (MKT-REQ-012), and forgets past daily request counts (MKT-REQ-006). Each
// batch commits once with its audit events and pointer events.
func (w *Worker) expireChatRequests(ctx context.Context) error {
	cutoff := time.Now().UTC().Add(-chatRequestLifetime)
	var failures []error
	for _, step := range []struct {
		name string
		list func(*sqlc.Queries) ([]int32, error)
		run  func(*sqlc.Queries, int32) ([]contactChange, error)
	}{
		{"expire chat requests", func(q *sqlc.Queries) ([]int32, error) {
			return q.ListExpirableChatRequestShards(ctx,
				pgtype.Timestamptz{Time: cutoff, Valid: true})
		}, func(q *sqlc.Queries, number int32) ([]contactChange, error) {
			rows, err := q.ExpirePendingChatRequests(ctx,
				sqlc.ExpirePendingChatRequestsParams{
					CountryShardID: number,
					CutoffSentAt:   pgtype.Timestamptz{Time: cutoff, Valid: true},
					BatchSize:      chatRequestExpiryBatchSize, TenantID: w.tenantID,
				})
			if err != nil {
				return nil, err
			}
			changes := make([]contactChange, len(rows))
			for index, row := range rows {
				if row.AuditRows != int64(len(rows)) {
					return nil, fmt.Errorf("incomplete chat request expiry")
				}
				changes[index] = contactChange{row.OrgDid, row.HubUserDid}
			}
			return changes, nil
		}},
		{"lift chat request blocks", func(q *sqlc.Queries) ([]int32, error) {
			return q.ListLiftedChatRequestBlockShards(ctx)
		}, func(q *sqlc.Queries, number int32) ([]contactChange, error) {
			rows, err := q.LiftChatRequestSenderBlocks(ctx,
				sqlc.LiftChatRequestSenderBlocksParams{
					CountryShardID: number,
					BatchSize:      chatRequestExpiryBatchSize, TenantID: w.tenantID,
				})
			if err != nil {
				return nil, err
			}
			changes := make([]contactChange, len(rows))
			for index, row := range rows {
				if row.AuditRows != int64(len(rows)) {
					return nil, fmt.Errorf("incomplete chat request block lift")
				}
				changes[index] = contactChange{row.OrgDid, row.HubUserDid}
			}
			return changes, nil
		}},
	} {
		total := 0
		numbers, err := step.list(sqlc.New(w.chatRequestExpiryDB))
		if err != nil {
			return fmt.Errorf("%s: list country shards: %w", step.name, err)
		}
		if err := eachCountryShard(ctx, numbers, maxChatRequestExpiryBatches,
			func(number int32) (bool, error) {
				changed, err := chatRequestBatch(
					ctx, w.chatRequestExpiryDB, number, step.run)
				total += changed
				return changed >= chatRequestExpiryBatchSize, err
			}); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", step.name, err))
		}
		if total > 0 {
			w.log.Info("chat requests housekept", "event", "chat_requests_housekept",
				"step", step.name, "count", total)
		}
	}
	failures = append(failures,
		w.pruneAgencyChatRequestCreations(ctx),
		w.pruneHubChatRequestCreations(ctx))
	return errors.Join(failures...)
}

func (w *Worker) pruneAgencyChatRequestCreations(ctx context.Context) error {
	numbers, err := w.queries.ListPrunableOrgChatRequestCreationsShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with agency creations: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxChatRequestExpiryBatches,
		func(number int32) (bool, error) {
			var count int
			err := w.write(ctx, number, func(q sqlc.Querier) error {
				pruned, err := q.PruneOrgChatRequestCreations(ctx,
					sqlc.PruneOrgChatRequestCreationsParams{
						CountryShardID: number,
						BatchSize:      chatRequestExpiryBatchSize,
						TenantID:       w.tenantID,
					})
				count = len(pruned)
				return err
			})
			if err != nil {
				return false, fmt.Errorf("prune agency chat request creations: %w", err)
			}
			return count >= chatRequestExpiryBatchSize, nil
		})
}

func (w *Worker) pruneHubChatRequestCreations(ctx context.Context) error {
	numbers, err := w.queries.ListPrunableHubChatRequestCreationsShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with Hub creations: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxChatRequestExpiryBatches,
		func(number int32) (bool, error) {
			var count int
			err := w.write(ctx, number, func(q sqlc.Querier) error {
				pruned, err := q.PruneHubChatRequestCreations(ctx,
					sqlc.PruneHubChatRequestCreationsParams{
						CountryShardID: number,
						BatchSize:      chatRequestExpiryBatchSize,
						TenantID:       w.tenantID,
					})
				count = len(pruned)
				return err
			})
			if err != nil {
				return false, fmt.Errorf("prune Hub chat request creations: %w", err)
			}
			return count >= chatRequestExpiryBatchSize, nil
		})
}

func chatRequestBatch(
	ctx context.Context, db *pgxpool.Pool, number int32,
	run func(*sqlc.Queries, int32) ([]contactChange, error),
) (int, error) {
	tx, err := shardtx.Begin(ctx, db, number)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	changes, err := run(q, number)
	if err != nil || len(changes) == 0 {
		return 0, err
	}
	synced := make(map[contactChange]bool, len(changes))
	for _, change := range changes {
		if synced[change] {
			continue
		}
		synced[change] = true
		if err := agencycontacts.SyncPointer(ctx, q, change.orgDID,
			change.hubDID, agencycontacts.NoNotice); err != nil {
			return 0, err
		}
	}
	return len(changes), tx.Commit(ctx)
}
