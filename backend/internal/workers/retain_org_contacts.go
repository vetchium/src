package workers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/agencycontacts"
	"backend/internal/db/sqlc"
	"backend/internal/shardtx"
)

const (
	contactRetentionBatchSize  = 100
	maxContactRetentionBatches = 10
)

// retainOrgContacts removes Contacts and conversations whose retention period passed
// (MKT-CON-004, MKT-CNV-009, MKT-CNV-011) and forgets past daily creation counts (MKT-CON-005, MKT-CNV-003).
func (w *Worker) retainOrgContacts(ctx context.Context) error {
	cutoff := time.Now().UTC().Add(-w.deletedPartyConversationRetention)
	return errors.Join(
		w.retainIdleContacts(ctx),
		w.retainConversations(ctx, cutoff,
			w.queries.ListOrgConversationRetentionShards,
			func(number int32) ([]pair, error) {
				rows, err := w.queries.ListOrgConversationsDueForRetention(ctx,
					sqlc.ListOrgConversationsDueForRetentionParams{
						CountryShardID: number, BatchSize: contactRetentionBatchSize,
					})
				ids := make([]pair, len(rows))
				for index, row := range rows {
					ids[index] = pair{row.OrgDid, row.HubUserDid}
				}
				return ids, err
			}),
		w.retainConversations(ctx, cutoff,
			func(ctx context.Context) ([]int32, error) {
				return w.queries.ListDeletedPartyConversationRetentionShards(ctx,
					pgtype.Timestamptz{Time: cutoff, Valid: true})
			},
			func(number int32) ([]pair, error) {
				rows, err := w.queries.ListDeletedPartyConversationsDueForRetention(ctx,
					sqlc.ListDeletedPartyConversationsDueForRetentionParams{
						CountryShardID:       number,
						CutoffPartyDeletedAt: pgtype.Timestamptz{Time: cutoff, Valid: true},
						BatchSize:            contactRetentionBatchSize,
					})
				ids := make([]pair, len(rows))
				for index, row := range rows {
					ids[index] = pair{row.OrgDid, row.HubUserDid}
				}
				return ids, err
			}),
		w.pruneContactCreations(ctx),
	)
}

func (w *Worker) retainIdleContacts(ctx context.Context) error {
	removed := 0
	numbers, err := w.queries.ListOrgContactRetentionShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with idle contacts: %w", err)
	}
	err = eachCountryShard(ctx, numbers, maxContactRetentionBatches,
		func(number int32) (bool, error) {
			due, err := w.queries.ListOrgContactsDueForRetention(ctx,
				sqlc.ListOrgContactsDueForRetentionParams{
					CountryShardID: number, BatchSize: contactRetentionBatchSize,
				})
			if err != nil {
				return false, fmt.Errorf("list contacts due for retention: %w", err)
			}
			for _, row := range due {
				done, err := retainContact(ctx, w.contactRetentionDB, w.tenantID,
					number, pair{row.OrgDid, row.HubUserDid})
				if err != nil {
					return false, fmt.Errorf("retain contact: %w", err)
				}
				if done {
					removed++
				}
			}
			return len(due) >= contactRetentionBatchSize, nil
		})
	if removed > 0 {
		w.log.Info("contacts removed", "event", "contacts_retained",
			"count", removed)
	}
	return err
}

func (w *Worker) retainConversations(
	ctx context.Context, cutoff time.Time,
	shards func(context.Context) ([]int32, error),
	list func(number int32) ([]pair, error),
) error {
	removed := 0
	numbers, err := shards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with idle conversations: %w", err)
	}
	err = eachCountryShard(ctx, numbers, maxContactRetentionBatches,
		func(number int32) (bool, error) {
			due, err := list(number)
			if err != nil {
				return false, fmt.Errorf(
					"list conversations due for retention: %w", err)
			}
			for _, id := range due {
				done, err := retainConversation(
					ctx, w.contactRetentionDB, w.tenantID, number, id, cutoff)
				if err != nil {
					return false, fmt.Errorf("retain conversation: %w", err)
				}
				if done {
					removed++
				}
			}
			return len(due) >= contactRetentionBatchSize, nil
		})
	if removed > 0 {
		w.log.Info("conversations removed", "event", "conversations_retained",
			"count", removed)
	}
	return err
}

func (w *Worker) pruneContactCreations(ctx context.Context) error {
	numbers, err := w.queries.ListPrunableOrgContactCreationsShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with contact creations: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxContactRetentionBatches,
		func(number int32) (bool, error) {
			var count int
			err := w.write(ctx, number, func(q sqlc.Querier) error {
				pruned, err := q.PruneOrgContactCreations(ctx,
					sqlc.PruneOrgContactCreationsParams{
						CountryShardID: number,
						BatchSize:      contactRetentionBatchSize,
						TenantID:       w.tenantID,
					})
				count = len(pruned)
				return err
			})
			if err != nil {
				return false, fmt.Errorf("prune contact creations: %w", err)
			}
			return count >= contactRetentionBatchSize, nil
		})
}

type pair struct {
	orgDID, hubDID pgtype.UUID
}

// retainContact deletes one Contact with its notes once its retention period
// has passed, enqueuing its pointer removal to the Hub tenant in the same
// transaction.
func retainContact(
	ctx context.Context, db *pgxpool.Pool, tenantID string, number int32,
	id pair,
) (bool, error) {
	tx, err := shardtx.Begin(ctx, db, number)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	row, err := q.RetainOrgContact(ctx, sqlc.RetainOrgContactParams{
		OrgDid: id.orgDID, HubUserDid: id.hubDID, TenantID: tenantID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if row.AuditRows != 1 {
		return false, fmt.Errorf("incomplete contact retention")
	}
	if err := agencycontacts.RemovePointer(ctx, q, row.OrgDid, row.HubUserDid,
		row.PointerVersion); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// retainConversation deletes one conversation whose retention passed. Its
// Contact stays while it has notes, and goes with the conversation otherwise
// (MKT-CON-004). Neither counts as the Contact's activity.
func retainConversation(
	ctx context.Context, db *pgxpool.Pool, tenantID string, number int32,
	id pair, cutoff time.Time,
) (bool, error) {
	tx, err := shardtx.Begin(ctx, db, number)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	row, err := q.RetainOrgConversation(ctx, sqlc.RetainOrgConversationParams{
		OrgDid:               id.orgDID,
		HubUserDid:           id.hubDID,
		CutoffPartyDeletedAt: pgtype.Timestamptz{Time: cutoff, Valid: true},
		TenantID:             tenantID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if row.AuditRows != 1 {
		return false, fmt.Errorf("incomplete conversation retention")
	}
	gone, err := q.DeleteUnusedOrgContact(ctx, sqlc.DeleteUnusedOrgContactParams{
		OrgDid: row.OrgDid, HubUserDid: row.HubUserDid, TenantID: tenantID,
		ActorType: "worker", ActorID: "retain-org-contacts", Source: "workers",
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		err = agencycontacts.SyncPointer(ctx, q, row.OrgDid, row.HubUserDid, agencycontacts.NoNotice)
	case err != nil:
		return false, err
	default:
		err = agencycontacts.RemovePointer(ctx, q, row.OrgDid, row.HubUserDid,
			gone.PointerVersion)
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
