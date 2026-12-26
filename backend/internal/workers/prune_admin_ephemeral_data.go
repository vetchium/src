package workers

import (
	"context"
	"fmt"

	"backend/internal/db/sqlc"
)

type adminEphemeralDelete struct {
	name string
	run  func(sqlc.Querier, context.Context, string) (int64, error)
}

func (w *Worker) pruneAdminEphemeralData(ctx context.Context) error {
	deletes := []adminEphemeralDelete{
		{"login challenges", sqlc.Querier.PruneAdminLoginChallenges},
		{"TOTP enrollments", sqlc.Querier.PruneAdminTOTPEnrollments},
		{"password resets", sqlc.Querier.PruneAdminPasswordResets},
		{"invitations", sqlc.Querier.PruneAdminInvitations},
		{
			"consumed TOTP recovery codes",
			sqlc.Querier.PruneConsumedAdminTOTPRecoveryCodes,
		},
		{"email outbox rows", sqlc.Querier.PruneAdminEmailOutbox},
	}
	for _, deletion := range deletes {
		var count int64
		err := w.write(ctx, noAccountShard, func(q sqlc.Querier) (err error) {
			count, err = deletion.run(q, ctx, w.tenantID)
			return err
		})
		if err != nil {
			return fmt.Errorf("prune admin %s: %w", deletion.name, err)
		}
		if count > 0 {
			w.log.Info("admin ephemeral data deleted", "kind", deletion.name, "count", count)
		}
	}
	return nil
}
