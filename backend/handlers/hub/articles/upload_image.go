// Package articles serves the Hub Article operations
// (agent-guides/articles.md).
package articles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	"github.com/vetchium/src/typespec/hub/subscriptions"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	"backend/internal/imagesanitize"
	"backend/internal/middleware"
	"backend/internal/shardtx"
	"backend/internal/uploadkey"
)

const uploadImageOperation = "hub:articles:upload-image"

// The sides and the area of ART-IMG-006.
var imageLimits = imagesanitize.Limits{
	MaxBytes:     articlesspec.MaxImageBytes,
	MinDimension: 16,
	MaxLongSide:  7680,
	MaxShortSide: 7680,
	MaxPixels:    33_177_600,
}

// imageUpload is one request after its bytes are sanitized.
type imageUpload struct {
	countryShardID int32
	did, objectID  pgtype.UUID
	key            common.IdempotencyKey
	digest         [32]byte
	picture        imagesanitize.Image
}

//vetchium:multiple-commits stages the image, stores its bytes in object storage, then activates it
func UploadImage(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		if s.ArticleImages == nil {
			s.InternalError(ctx, w, "article image storage unavailable",
				errors.New("missing article image store"))
			return
		}
		contentType := articlesspec.ImageContentType(r.Header.Get("Content-Type"))
		if !articlesspec.IsImageContentType(contentType) {
			s.Problem(ctx, w, hubproblem.HubArticleImageInvalidError)
			return
		}
		if r.ContentLength > articlesspec.MaxImageBytes {
			s.Problem(ctx, w, hubproblem.HubArticleImageTooLargeError)
			return
		}
		// The extra byte tells an exact-limit body from an oversized one
		// without an unbounded read.
		source, err := io.ReadAll(
			io.LimitReader(r.Body, articlesspec.MaxImageBytes+1))
		if err != nil {
			s.Problem(ctx, w, hubproblem.HubArticleImageInvalidError)
			return
		}
		picture, err := imagesanitize.Sanitize(
			imageLimits, string(contentType), source)
		if errors.Is(err, imagesanitize.ErrTooLarge) {
			s.Problem(ctx, w, hubproblem.HubArticleImageTooLargeError)
			return
		}
		if errors.Is(err, imagesanitize.ErrInvalidImage) {
			s.Problem(ctx, w, hubproblem.HubArticleImageInvalidError)
			return
		}
		if err != nil {
			s.InternalError(ctx, w, "sanitize article image", err)
			return
		}
		identity, _ := middleware.HubIdentityFromContext(ctx)
		upload := imageUpload{
			countryShardID: identity.CountryShardID, did: identity.UserDID,
			objectID: uploadkey.ObjectID(
				s.CredentialSubkey("article-image-object-id"),
				identity.UserDID, key),
			key:     key,
			digest:  uploadkey.RequestDigest(string(contentType), source),
			picture: picture,
		}
		replay, apiProblem, err := prepareImageUpload(ctx, s, upload)
		if apiProblem != nil {
			s.Problem(ctx, w, apiProblem)
			return
		}
		if err != nil {
			s.InternalError(ctx, w, "prepare article image", err)
			return
		}
		if replay {
			writeImage(s, w, r, upload)
			return
		}
		putCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = s.ArticleImages.PutArticleImage(putCtx, upload.objectID, picture)
		cancel()
		if err != nil {
			// The staged row survives. A retry may put the identical bytes, and
			// the deletion job removes an abandoned attempt.
			s.InternalError(ctx, w, "store article image", err)
			return
		}
		apiProblem, err = activateImageUpload(ctx, s, upload)
		if apiProblem != nil {
			s.Problem(ctx, w, apiProblem)
			return
		}
		if err != nil {
			s.InternalError(ctx, w, "activate article image", err)
			return
		}
		writeImage(s, w, r, upload)
	}
}

// writeImage signs the URL anew, so a replay carries a usable one.
func writeImage(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	upload imageUpload,
) {
	url, err := s.ArticleImages.SignArticleImageGet(r.Context(), upload.objectID)
	if err != nil {
		s.InternalError(r.Context(), w, "sign article image", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.JSON(r.Context(), w, http.StatusCreated, articlesspec.ArticleImage{
		ImageID: dbvalue.FormatUUID(upload.objectID), URL: url,
		Width: int32(upload.picture.Width), Height: int32(upload.picture.Height),
	})
}

// prepareImageUpload commits the staged row and the pending ledger entry.
// replay reports that an earlier request with this key already finished.
func prepareImageUpload(
	ctx context.Context, s *hubruntime.Server, upload imageUpload,
) (bool, problem.Body, error) {
	tx, err := shardtx.Begin(ctx, s.DB, upload.countryShardID)
	if err != nil {
		return false, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	if err := q.LockIdempotency(ctx, upload.lockID()); err != nil {
		return false, nil, err
	}
	lookup := upload.lookup()
	if err := q.DeleteExpiredIdempotency(
		ctx, sqlc.DeleteExpiredIdempotencyParams(lookup),
	); err != nil {
		return false, nil, err
	}
	stored, err := q.GetIdempotency(ctx, lookup)
	switch {
	case err == nil:
		if !bytes.Equal(stored.RequestDigest, upload.digest[:]) {
			return false, problem.IdempotencyKeyConflictError, nil
		}
		if stored.ResponseStatus.Valid {
			if stored.ResponseStatus.Int32 != http.StatusCreated {
				return false, nil, fmt.Errorf(
					"unexpected image replay status %d", stored.ResponseStatus.Int32)
			}
			return true, nil, tx.Commit(ctx)
		}
	case errors.Is(err, pgx.ErrNoRows):
		if err := q.CreateIdempotency(ctx, sqlc.CreateIdempotencyParams{
			Operation:      uploadImageOperation,
			BindingID:      dbvalue.FormatUUID(upload.did),
			IdempotencyKey: string(upload.key),
			RequestDigest:  upload.digest[:],
			ExpiresAt:      dbvalue.Timestamp(s.CurrentTime().Add(24 * time.Hour)),
		}); err != nil {
			return false, nil, err
		}
	default:
		return false, nil, err
	}
	staged, err := q.GetHubArticleImageUpload(ctx,
		sqlc.GetHubArticleImageUploadParams{
			ObjectID: upload.objectID, HubUserDid: upload.did,
			EntitledPlanOids: entitledPlans(),
		})
	if err == nil {
		if apiProblem := resumable(s, staged); apiProblem != nil {
			return false, apiProblem, nil
		}
		if !bytes.Equal(staged.ContentSha256, upload.picture.SHA256[:]) {
			return false, nil, fmt.Errorf("staged image digest differs from request")
		}
		return false, nil, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, nil, err
	}
	format := sqlc.VetchiumHubArticleImageFormatJpeg
	if upload.picture.ContentType == imagesanitize.PNG {
		format = sqlc.VetchiumHubArticleImageFormatPng
	}
	row, err := q.StageHubArticleImage(ctx, sqlc.StageHubArticleImageParams{
		ObjectID: upload.objectID, HubUserDid: upload.did, Format: format,
		ByteSize:         int32(len(upload.picture.Bytes)),
		Width:            int32(upload.picture.Width),
		Height:           int32(upload.picture.Height),
		ContentSha256:    upload.picture.SHA256[:],
		EntitledPlanOids: entitledPlans(), CapLimit: articlesspec.MaxUnusedImages,
		TenantID: s.TenantID, IdempotencyKey: dbvalue.Text(string(upload.key)),
	})
	if err != nil {
		return false, nil, err
	}
	if row.InsertedRows == 0 {
		switch {
		case !row.PlanEntitled:
			return false, planRequired(), nil
		case row.LimitReached:
			return false, hubproblem.HubArticleImageLimitReachedError, nil
		default:
			return false, nil, fmt.Errorf("article image was not staged")
		}
	}
	return false, nil, tx.Commit(ctx)
}

// resumable tells whether a staged upload can still be finished. One that
// expired, or was already queued for deletion, makes its key unusable.
func resumable(
	s *hubruntime.Server, staged sqlc.GetHubArticleImageUploadRow,
) problem.Body {
	if !staged.PlanEntitled {
		return planRequired()
	}
	if staged.State != sqlc.VetchiumHubArticleImageStateUploading ||
		!staged.UploadExpiresAt.Valid ||
		!staged.UploadExpiresAt.Time.After(s.CurrentTime()) {
		return problem.IdempotencyKeyConflictError
	}
	return nil
}

// activateImageUpload commits the stored image and the completed ledger entry
// together.
func activateImageUpload(
	ctx context.Context, s *hubruntime.Server, upload imageUpload,
) (problem.Body, error) {
	tx, err := shardtx.Begin(ctx, s.DB, upload.countryShardID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	if err := q.LockIdempotency(ctx, upload.lockID()); err != nil {
		return nil, err
	}
	stored, err := q.GetIdempotency(ctx, upload.lookup())
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(stored.RequestDigest, upload.digest[:]) {
		return problem.IdempotencyKeyConflictError, nil
	}
	if stored.ResponseStatus.Valid {
		// A concurrent retry finished first.
		return nil, tx.Commit(ctx)
	}
	staged, err := q.GetHubArticleImageUpload(ctx,
		sqlc.GetHubArticleImageUploadParams{
			ObjectID: upload.objectID, HubUserDid: upload.did,
			EntitledPlanOids: entitledPlans(),
		})
	if errors.Is(err, pgx.ErrNoRows) {
		return problem.IdempotencyKeyConflictError, nil
	}
	if err != nil {
		return nil, err
	}
	if apiProblem := resumable(s, staged); apiProblem != nil {
		return apiProblem, nil
	}
	if _, err := q.ActivateHubArticleImage(ctx, sqlc.ActivateHubArticleImageParams{
		ObjectID: upload.objectID, HubUserDid: upload.did,
		EntitledPlanOids: entitledPlans(), TenantID: s.TenantID,
		IdempotencyKey: dbvalue.Text(string(upload.key)),
	}); errors.Is(err, pgx.ErrNoRows) {
		return problem.IdempotencyKeyConflictError, nil
	} else if err != nil {
		return nil, err
	}
	// The replayed response is built from the request; nothing is secret.
	ciphertext, err := s.EncryptIdempotency(
		ctx, upload.countryShardID, []byte("{}"))
	if err != nil {
		return nil, err
	}
	if err := q.CompleteIdempotency(ctx, sqlc.CompleteIdempotencyParams{
		Operation: uploadImageOperation, BindingID: dbvalue.FormatUUID(upload.did),
		IdempotencyKey:     string(upload.key),
		ResponseStatus:     pgtype.Int4{Int32: http.StatusCreated, Valid: true},
		ResponseCiphertext: ciphertext,
	}); err != nil {
		return nil, err
	}
	return nil, tx.Commit(ctx)
}

func (u imageUpload) lookup() sqlc.GetIdempotencyParams {
	return sqlc.GetIdempotencyParams{
		Operation: uploadImageOperation, BindingID: dbvalue.FormatUUID(u.did),
		IdempotencyKey: string(u.key),
	}
}

func (u imageUpload) lockID() string {
	return uploadImageOperation + ":" + dbvalue.FormatUUID(u.did) + ":" +
		string(u.key)
}

// Writing Articles needs Silver or above (ART-GEN-002).
func entitledPlans() []string {
	plans := subscriptions.PlansAtOrAbove(subscriptions.SilverTier)
	oids := make([]string, 0, len(plans))
	for _, plan := range plans {
		oids = append(oids, string(plan))
	}
	return oids
}

func planRequired() problem.Body {
	return hubproblem.PlanRequiredError(subscriptions.SilverTier)
}
