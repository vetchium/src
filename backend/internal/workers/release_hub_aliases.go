package workers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
)

const maxAliasReleaseBatchSize = 100

type AliasReleaseDirectory interface {
	SetHubAlias(context.Context, directoryspec.SetHubAliasRequest) (
		directoryclient.Outcome, error,
	)
}

type aliasReleaseQueries interface {
	ListRecoverableHubAliasReleaseShards(context.Context) ([]int32, error)
	ListRecoverableHubAliasReleases(
		context.Context, sqlc.ListRecoverableHubAliasReleasesParams,
	) (
		[]sqlc.VetchiumFederationOperation, error,
	)
	RecordFederationOperationRetry(context.Context,
		sqlc.RecordFederationOperationRetryParams) (int64, error)
	ResolveFederationOperation(context.Context,
		sqlc.ResolveFederationOperationParams) (sqlc.ResolveFederationOperationRow, error)
}

func (w *Worker) releaseDowngradedHubAliases(ctx context.Context) error {
	numbers, err := w.aliasReleaseQueries.ListRecoverableHubAliasReleaseShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with downgraded Hub aliases: %w", err)
	}
	// One batch for each number: a command stays listed until it resolves.
	return eachCountryShard(ctx, numbers, len(numbers),
		func(number int32) (bool, error) {
			operations, err := w.aliasReleaseQueries.ListRecoverableHubAliasReleases(ctx,
				sqlc.ListRecoverableHubAliasReleasesParams{
					CountryShardID: number, BatchSize: maxAliasReleaseBatchSize,
				})
			if err != nil {
				return false, fmt.Errorf("list downgraded Hub aliases: %w", err)
			}
			for _, operation := range operations {
				if err := w.releaseDowngradedHubAlias(ctx, operation); err != nil {
					return false, err
				}
			}
			return false, nil
		})
}

func (w *Worker) releaseDowngradedHubAlias(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
) error {
	if operation.TargetAuthority != "global-directory" ||
		operation.Kind != "hub-alias-release" ||
		!bytes.Equal(operation.RequestDigest, digestAliasRelease(operation.PayloadBytes)) {
		return fmt.Errorf("invalid Hub alias release operation %s",
			dbvalue.FormatUUID(operation.OperationID))
	}
	var request directoryspec.SetHubAliasRequest
	if err := json.Unmarshal(operation.PayloadBytes, &request); err != nil {
		return fmt.Errorf("decode Hub alias release operation: %w", err)
	}
	request.CommandID = directoryspec.CommandID(dbvalue.FormatUUID(operation.CommandID))
	if len(request.Validate()) != 0 || request.DowngradeReleaseIfAlias == nil ||
		string(request.HubUserDID) != operation.AggregateID {
		return fmt.Errorf("invalid Hub alias release payload for %s",
			dbvalue.FormatUUID(operation.OperationID))
	}
	outcome, err := w.aliasReleaseDirectory.SetHubAlias(ctx, request)
	if err != nil {
		return w.retryAliasRelease(ctx, operation,
			"directory command outcome unknown")
	}
	if outcome.Status >= http.StatusInternalServerError ||
		outcome.Status == http.StatusTooManyRequests {
		return w.retryAliasRelease(ctx, operation,
			"directory temporarily unavailable")
	}
	state := sqlc.VetchiumFederationOperationStateFailed
	if outcome.Status == http.StatusOK {
		if outcome.Principal == nil ||
			outcome.Principal.HubUserDID != hubspec.HubUserDID(operation.AggregateID) ||
			outcome.Principal.HomeTenantID != directoryspec.TenantID(w.tenantID) {
			return w.retryAliasRelease(ctx, operation,
				"directory returned an inconsistent principal")
		}
		state = sqlc.VetchiumFederationOperationStateSucceeded
	}
	if err := w.aliasReleaseWrite(ctx, operation.CountryShardID,
		func(q aliasReleaseQueries) error {
			_, err := q.ResolveFederationOperation(ctx,
				sqlc.ResolveFederationOperationParams{
					OperationID: operation.OperationID, State: state,
					ResponseStatus:     pgtype.Int4{Int32: int32(outcome.Status), Valid: true},
					ResponseCiphertext: []byte{},
					TenantID:           w.tenantID, ActorType: "worker",
					ActorID: aliasReleaseActor, Source: "workers",
				})
			return err
		}); err != nil {
		return fmt.Errorf("resolve Hub alias release: %w", err)
	}
	if state == sqlc.VetchiumFederationOperationStateFailed {
		w.log.Error("Hub alias release rejected by directory",
			"event", "hub_alias_release_failed",
			"operationID", dbvalue.FormatUUID(operation.OperationID),
			"status", outcome.Status)
	}
	return nil
}

func (w *Worker) retryAliasRelease(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
	reason string,
) error {
	operationID := operation.OperationID
	var updated int64
	err := w.aliasReleaseWrite(ctx, operation.CountryShardID,
		func(q aliasReleaseQueries) (err error) {
			updated, err = q.RecordFederationOperationRetry(ctx,
				sqlc.RecordFederationOperationRetryParams{
					OperationID: operationID, LastError: reason,
					TenantID: w.tenantID, ActorType: "worker",
					ActorID: aliasReleaseActor, Source: "workers",
				})
			return err
		})
	if err != nil {
		return fmt.Errorf("retry Hub alias release: %w", err)
	}
	if updated != 1 {
		return fmt.Errorf("hub alias release operation no longer pending")
	}
	w.log.Warn("Hub alias release retry scheduled",
		"event", "hub_alias_release_retry",
		"operationID", dbvalue.FormatUUID(operationID), "reason", reason)
	return nil
}

func digestAliasRelease(payload []byte) []byte {
	digest := sha256.Sum256(payload)
	return digest[:]
}
