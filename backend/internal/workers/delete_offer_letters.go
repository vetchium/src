package workers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

const maxOfferLetterDeletionBatchSize = 100

// OfferLetterStore removes the bytes of an offer letter. Deletion is
// idempotent.
type OfferLetterStore interface {
	DeleteOfferLetter(context.Context, pgtype.UUID) error
}

type offerLetterDeletionQueries interface {
	ListExpiredOrgOfferLetterShards(context.Context) ([]int32, error)
	ListDueOrgOfferLetterDeletionShards(context.Context) ([]int32, error)
	QueueExpiredOrgOfferLetters(
		context.Context, sqlc.QueueExpiredOrgOfferLettersParams,
	) (int32, error)
	ClaimOrgOfferLetterDeletion(context.Context,
		sqlc.ClaimOrgOfferLetterDeletionParams) (
		sqlc.ClaimOrgOfferLetterDeletionRow, error,
	)
	RetryOrgOfferLetterDeletion(context.Context,
		sqlc.RetryOrgOfferLetterDeletionParams) (int64, error)
	CompleteOrgOfferLetterDeletion(context.Context,
		sqlc.CompleteOrgOfferLetterDeletionParams) (pgtype.UUID, error)
}

// EnableOfferLetterDeletion removes the bytes of every offer letter no offer
// claimed: superseded by a newer upload, or unclaimed past its window. The
// database reference is gone at once; this retries until the object store
// confirms.
func (w *Worker) EnableOfferLetterDeletion(store OfferLetterStore) {
	w.offerLetterStore = store
	w.jobs = append(w.jobs, periodicJob{
		name: "delete-offer-letters", interval: w.pictureDeletionInterval,
		run: w.deleteOfferLetters,
	})
}

func (w *Worker) deleteOfferLetters(ctx context.Context) error {
	return errors.Join(w.queueExpiredOfferLetter(ctx), w.deleteDueOfferLetter(ctx))
}

func (w *Worker) queueExpiredOfferLetter(ctx context.Context) error {
	numbers, err := w.offerLetterQueries.ListExpiredOrgOfferLetterShards(ctx)
	if err != nil {
		return fmt.Errorf("list expired offer letter uploads: %w", err)
	}
	return eachCountryShard(ctx, numbers, len(numbers),
		func(number int32) (bool, error) {
			if err := w.offerLetterWrite(ctx, number, func(q offerLetterDeletionQueries) error {
				_, err := q.QueueExpiredOrgOfferLetters(ctx,
					sqlc.QueueExpiredOrgOfferLettersParams{
						CountryShardID: number, TenantID: w.tenantID,
					})
				return err
			}); err != nil {
				return false, fmt.Errorf("queue expired offer letter uploads: %w", err)
			}
			return false, nil
		})
}

func (w *Worker) deleteDueOfferLetter(ctx context.Context) error {
	numbers, err := w.offerLetterQueries.ListDueOrgOfferLetterDeletionShards(ctx)
	if err != nil {
		return fmt.Errorf("list due offer letter deletions: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxOfferLetterDeletionBatchSize,
		func(number int32) (bool, error) {
			leaseToken, err := dbvalue.NewUUID()
			if err != nil {
				return false, err
			}
			var row sqlc.ClaimOrgOfferLetterDeletionRow
			err = w.offerLetterWrite(ctx, number, func(q offerLetterDeletionQueries) (err error) {
				row, err = q.ClaimOrgOfferLetterDeletion(ctx,
					sqlc.ClaimOrgOfferLetterDeletionParams{
						CountryShardID: number, LeaseToken: leaseToken, TenantID: w.tenantID,
					})
				return err
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			if err != nil {
				return false, fmt.Errorf("claim offer letter deletion: %w", err)
			}
			deleteCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			deleteErr := w.offerLetterStore.DeleteOfferLetter(deleteCtx, row.ObjectID)
			cancel()
			if deleteErr != nil {
				w.log.Warn("offer letter object deletion failed",
					"event", "offer_letter_delete_retry",
					"objectID", dbvalue.FormatUUID(row.ObjectID))
				var updated int64
				err := w.offerLetterWrite(ctx, number, func(
					q offerLetterDeletionQueries,
				) (err error) {
					updated, err = q.RetryOrgOfferLetterDeletion(ctx,
						sqlc.RetryOrgOfferLetterDeletionParams{
							ObjectID: row.ObjectID, LeaseToken: leaseToken,
							LastError: "object-store deletion failed",
							TenantID:  w.tenantID,
						})
					return err
				})
				if err != nil {
					return false, fmt.Errorf("retry offer letter deletion: %w", err)
				}
				if updated != 1 {
					return false, fmt.Errorf("offer letter deletion lease was lost")
				}
				return true, nil
			}
			if err := w.offerLetterWrite(ctx, number, func(q offerLetterDeletionQueries) error {
				_, err := q.CompleteOrgOfferLetterDeletion(ctx,
					sqlc.CompleteOrgOfferLetterDeletionParams{
						ObjectID: row.ObjectID, LeaseToken: leaseToken, TenantID: w.tenantID,
					})
				return err
			}); err != nil {
				return false, fmt.Errorf("complete offer letter deletion: %w", err)
			}
			return true, nil
		})
}
