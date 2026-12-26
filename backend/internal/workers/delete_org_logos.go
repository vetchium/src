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

const maxLogoDeletionBatchSize = 100

// LogoStore removes the bytes of an Org logo. Deletion is idempotent.
type LogoStore interface {
	DeleteLogo(context.Context, pgtype.UUID) error
}

type logoDeletionQueries interface {
	ListExpiredOrgLogoUploadShards(context.Context) ([]int32, error)
	ListDueOrgLogoDeletionShards(context.Context) ([]int32, error)
	QueueExpiredOrgLogoUploads(
		context.Context, sqlc.QueueExpiredOrgLogoUploadsParams,
	) (int32, error)
	ClaimOrgLogoDeletion(context.Context,
		sqlc.ClaimOrgLogoDeletionParams) (
		sqlc.ClaimOrgLogoDeletionRow, error,
	)
	RetryOrgLogoDeletion(context.Context, sqlc.RetryOrgLogoDeletionParams) (int64, error)
	CompleteOrgLogoDeletion(context.Context, sqlc.CompleteOrgLogoDeletionParams) (
		pgtype.UUID, error,
	)
}

// EnableOrgLogoDeletion removes the bytes of every logo the database no
// longer references: removed, replaced, abandoned mid-upload, or dropped with
// a plan below Silver. The database reference is gone at once; this retries
// until the object store confirms.
func (w *Worker) EnableOrgLogoDeletion(store LogoStore) {
	w.logoStore = store
	w.jobs = append(w.jobs, periodicJob{
		name: "delete-org-logos", interval: w.pictureDeletionInterval,
		run: w.deleteOrgLogos,
	})
}

func (w *Worker) deleteOrgLogos(ctx context.Context) error {
	return errors.Join(w.queueExpiredLogo(ctx), w.deleteDueLogo(ctx))
}

func (w *Worker) queueExpiredLogo(ctx context.Context) error {
	numbers, err := w.logoQueries.ListExpiredOrgLogoUploadShards(ctx)
	if err != nil {
		return fmt.Errorf("list expired Org logo uploads: %w", err)
	}
	return eachCountryShard(ctx, numbers, len(numbers),
		func(number int32) (bool, error) {
			if err := w.logoWrite(ctx, number, func(q logoDeletionQueries) error {
				_, err := q.QueueExpiredOrgLogoUploads(ctx,
					sqlc.QueueExpiredOrgLogoUploadsParams{
						CountryShardID: number, TenantID: w.tenantID,
					})
				return err
			}); err != nil {
				return false, fmt.Errorf("queue expired Org logo uploads: %w", err)
			}
			return false, nil
		})
}

func (w *Worker) deleteDueLogo(ctx context.Context) error {
	numbers, err := w.logoQueries.ListDueOrgLogoDeletionShards(ctx)
	if err != nil {
		return fmt.Errorf("list due Org logo deletions: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxLogoDeletionBatchSize,
		func(number int32) (bool, error) {
			leaseToken, err := dbvalue.NewUUID()
			if err != nil {
				return false, err
			}
			var row sqlc.ClaimOrgLogoDeletionRow
			err = w.logoWrite(ctx, number, func(q logoDeletionQueries) (err error) {
				row, err = q.ClaimOrgLogoDeletion(ctx,
					sqlc.ClaimOrgLogoDeletionParams{
						CountryShardID: number, LeaseToken: leaseToken, TenantID: w.tenantID,
					})
				return err
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			if err != nil {
				return false, fmt.Errorf("claim Org logo deletion: %w", err)
			}
			deleteCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			deleteErr := w.logoStore.DeleteLogo(deleteCtx, row.ObjectID)
			cancel()
			if deleteErr != nil {
				w.log.Warn("Org logo object deletion failed",
					"event", "org_logo_delete_retry",
					"objectID", dbvalue.FormatUUID(row.ObjectID))
				var updated int64
				err := w.logoWrite(ctx, number, func(q logoDeletionQueries) (err error) {
					updated, err = q.RetryOrgLogoDeletion(ctx,
						sqlc.RetryOrgLogoDeletionParams{
							ObjectID: row.ObjectID, LeaseToken: leaseToken,
							LastError: "object-store deletion failed",
							TenantID:  w.tenantID,
						})
					return err
				})
				if err != nil {
					return false, fmt.Errorf("retry Org logo deletion: %w", err)
				}
				if updated != 1 {
					return false, fmt.Errorf("logo deletion lease was lost")
				}
				return true, nil
			}
			if err := w.logoWrite(ctx, number, func(q logoDeletionQueries) error {
				_, err := q.CompleteOrgLogoDeletion(ctx,
					sqlc.CompleteOrgLogoDeletionParams{
						ObjectID: row.ObjectID, LeaseToken: leaseToken, TenantID: w.tenantID,
					})
				return err
			}); err != nil {
				return false, fmt.Errorf("complete Org logo deletion: %w", err)
			}
			return true, nil
		})
}
