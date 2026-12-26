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

const maxPictureDeletionBatchSize = 100

type PictureStore interface {
	Delete(context.Context, pgtype.UUID) error
}

type pictureDeletionQueries interface {
	ListExpiredHubProfilePictureUploadShards(context.Context) ([]int32, error)
	ListDueHubProfilePictureDeletionShards(context.Context) ([]int32, error)
	QueueExpiredHubProfilePictureUploads(
		context.Context, sqlc.QueueExpiredHubProfilePictureUploadsParams,
	) (int32, error)
	ClaimHubProfilePictureDeletion(context.Context,
		sqlc.ClaimHubProfilePictureDeletionParams) (
		sqlc.ClaimHubProfilePictureDeletionRow, error,
	)
	RetryHubProfilePictureDeletion(context.Context,
		sqlc.RetryHubProfilePictureDeletionParams) (int64, error)
	CompleteHubProfilePictureDeletion(context.Context,
		sqlc.CompleteHubProfilePictureDeletionParams) (pgtype.UUID, error)
}

func (w *Worker) deleteHubProfilePictures(ctx context.Context) error {
	return errors.Join(w.queueExpiredPicture(ctx), w.deleteDuePicture(ctx))
}

func (w *Worker) queueExpiredPicture(ctx context.Context) error {
	numbers, err := w.pictureQueries.ListExpiredHubProfilePictureUploadShards(ctx)
	if err != nil {
		return fmt.Errorf("list expired profile-picture uploads: %w", err)
	}
	return eachCountryShard(ctx, numbers, len(numbers),
		func(number int32) (bool, error) {
			if err := w.pictureWrite(ctx, number, func(q pictureDeletionQueries) error {
				_, err := q.QueueExpiredHubProfilePictureUploads(ctx,
					sqlc.QueueExpiredHubProfilePictureUploadsParams{
						CountryShardID: number, TenantID: w.tenantID,
					})
				return err
			}); err != nil {
				return false, fmt.Errorf("queue expired profile-picture uploads: %w", err)
			}
			return false, nil
		})
}

func (w *Worker) deleteDuePicture(ctx context.Context) error {
	numbers, err := w.pictureQueries.ListDueHubProfilePictureDeletionShards(ctx)
	if err != nil {
		return fmt.Errorf("list due profile-picture deletions: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxPictureDeletionBatchSize,
		func(number int32) (bool, error) {
			leaseToken, err := dbvalue.NewUUID()
			if err != nil {
				return false, err
			}
			var row sqlc.ClaimHubProfilePictureDeletionRow
			err = w.pictureWrite(ctx, number, func(q pictureDeletionQueries) (err error) {
				row, err = q.ClaimHubProfilePictureDeletion(ctx,
					sqlc.ClaimHubProfilePictureDeletionParams{
						CountryShardID: number, LeaseToken: leaseToken, TenantID: w.tenantID,
					})
				return err
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			if err != nil {
				return false, fmt.Errorf("claim profile-picture deletion: %w", err)
			}
			deleteCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			deleteErr := w.pictureStore.Delete(deleteCtx, row.ObjectID)
			cancel()
			if deleteErr != nil {
				w.log.Warn("profile-picture object deletion failed",
					"event", "profile_picture_delete_retry",
					"objectID", dbvalue.FormatUUID(row.ObjectID))
				var updated int64
				err := w.pictureWrite(ctx, number, func(q pictureDeletionQueries) (err error) {
					updated, err = q.RetryHubProfilePictureDeletion(ctx,
						sqlc.RetryHubProfilePictureDeletionParams{
							ObjectID: row.ObjectID, LeaseToken: leaseToken,
							LastError: "object-store deletion failed",
							TenantID:  w.tenantID,
						})
					return err
				})
				if err != nil {
					return false, fmt.Errorf("retry profile-picture deletion: %w", err)
				}
				if updated != 1 {
					return false, fmt.Errorf("profile-picture deletion lease was lost")
				}
				return true, nil
			}
			if err := w.pictureWrite(ctx, number, func(q pictureDeletionQueries) error {
				_, err := q.CompleteHubProfilePictureDeletion(ctx,
					sqlc.CompleteHubProfilePictureDeletionParams{
						ObjectID: row.ObjectID, LeaseToken: leaseToken, TenantID: w.tenantID,
					})
				return err
			}); err != nil {
				return false, fmt.Errorf("complete profile-picture deletion: %w", err)
			}
			return true, nil
		})
}
