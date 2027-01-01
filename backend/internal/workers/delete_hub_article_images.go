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

const (
	unusedArticleImageBatch           = 100
	maxArticleImageQueueBatches       = 100
	maxArticleImageDeletionsEachCycle = 100
)

// ArticleImageStore removes the bytes of an Article image. Deletion is
// idempotent.
type ArticleImageStore interface {
	DeleteArticleImage(context.Context, pgtype.UUID) error
}

type articleImageDeletionQueries interface {
	ListExpiredHubArticleImageShards(context.Context) ([]int32, error)
	ListDueHubArticleImageDeletionShards(context.Context) ([]int32, error)
	QueueExpiredHubArticleImageUploads(
		context.Context, sqlc.QueueExpiredHubArticleImageUploadsParams,
	) (int32, error)
	QueueUnusedHubArticleImages(
		context.Context, sqlc.QueueUnusedHubArticleImagesParams,
	) (int32, error)
	ClaimHubArticleImageDeletion(
		context.Context, sqlc.ClaimHubArticleImageDeletionParams,
	) (sqlc.ClaimHubArticleImageDeletionRow, error)
	RetryHubArticleImageDeletion(
		context.Context, sqlc.RetryHubArticleImageDeletionParams,
	) (int64, error)
	CompleteHubArticleImageDeletion(
		context.Context, sqlc.CompleteHubArticleImageDeletionParams,
	) (pgtype.UUID, error)
}

// EnableArticleImageDeletion removes the Article images that no Article has
// referenced for an hour, and abandoned uploads (ART-IMG-004).
func (w *Worker) EnableArticleImageDeletion(store ArticleImageStore) {
	w.articleImageStore = store
	w.jobs = append(w.jobs, periodicJob{
		name: "delete-hub-article-images", interval: w.pictureDeletionInterval,
		run: w.deleteHubArticleImages,
	})
}

func (w *Worker) deleteHubArticleImages(ctx context.Context) error {
	return errors.Join(
		w.queueArticleImages(ctx), w.deleteDueArticleImages(ctx),
	)
}

func (w *Worker) queueArticleImages(ctx context.Context) error {
	numbers, err := w.articleImageQueries.ListExpiredHubArticleImageShards(ctx)
	if err != nil {
		return fmt.Errorf("list Article images to queue: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxArticleImageQueueBatches,
		func(number int32) (bool, error) {
			var queued int32
			if err := w.articleImageWrite(ctx, number,
				func(q articleImageDeletionQueries) (err error) {
					if _, err = q.QueueExpiredHubArticleImageUploads(ctx,
						sqlc.QueueExpiredHubArticleImageUploadsParams{
							CountryShardID: number, TenantID: w.tenantID,
						}); err != nil {
						return err
					}
					queued, err = q.QueueUnusedHubArticleImages(ctx,
						sqlc.QueueUnusedHubArticleImagesParams{
							CountryShardID: number,
							Batch:          unusedArticleImageBatch,
							TenantID:       w.tenantID,
						})
					return err
				}); err != nil {
				return false, fmt.Errorf("queue Article images: %w", err)
			}
			return queued == unusedArticleImageBatch, nil
		})
}

func (w *Worker) deleteDueArticleImages(ctx context.Context) error {
	numbers, err := w.articleImageQueries.ListDueHubArticleImageDeletionShards(ctx)
	if err != nil {
		return fmt.Errorf("list due Article image deletions: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxArticleImageDeletionsEachCycle,
		w.deleteOneArticleImage(ctx))
}

// deleteOneArticleImage claims and deletes one due image of a number.
func (w *Worker) deleteOneArticleImage(
	ctx context.Context,
) func(number int32) (bool, error) {
	return func(number int32) (bool, error) {
		leaseToken, err := dbvalue.NewUUID()
		if err != nil {
			return false, err
		}
		var row sqlc.ClaimHubArticleImageDeletionRow
		err = w.articleImageWrite(ctx, number,
			func(q articleImageDeletionQueries) (err error) {
				row, err = q.ClaimHubArticleImageDeletion(ctx,
					sqlc.ClaimHubArticleImageDeletionParams{
						CountryShardID: number, LeaseToken: leaseToken,
						TenantID: w.tenantID,
					})
				return err
			})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("claim Article image deletion: %w", err)
		}
		deleteCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		deleteErr := w.articleImageStore.DeleteArticleImage(deleteCtx, row.ObjectID)
		cancel()
		if deleteErr != nil {
			w.log.Warn("Article image object deletion failed",
				"event", "article_image_delete_retry",
				"objectID", dbvalue.FormatUUID(row.ObjectID))
			var updated int64
			if err := w.articleImageWrite(ctx, number,
				func(q articleImageDeletionQueries) (err error) {
					updated, err = q.RetryHubArticleImageDeletion(ctx,
						sqlc.RetryHubArticleImageDeletionParams{
							ObjectID: row.ObjectID, LeaseToken: leaseToken,
							LastError: "object-store deletion failed",
							TenantID:  w.tenantID,
						})
					return err
				}); err != nil {
				return false, fmt.Errorf("retry Article image deletion: %w", err)
			}
			if updated != 1 {
				return false, fmt.Errorf("article image deletion lease was lost")
			}
			return true, nil
		}
		if err := w.articleImageWrite(ctx, number,
			func(q articleImageDeletionQueries) error {
				_, err := q.CompleteHubArticleImageDeletion(ctx,
					sqlc.CompleteHubArticleImageDeletionParams{
						ObjectID: row.ObjectID, LeaseToken: leaseToken,
						TenantID: w.tenantID,
					})
				return err
			}); err != nil {
			return false, fmt.Errorf("complete Article image deletion: %w", err)
		}
		return true, nil
	}
}
