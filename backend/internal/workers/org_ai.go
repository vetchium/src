package workers

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	subscriptionspec "github.com/vetchium/src/typespec/orgs/subscriptions"

	"backend/internal/appconfig"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

// orgAIBatches bounds one run; each batch is at most a hundred rows.
const orgAIBatches = 10

type orgAIQueries interface {
	ListOrgAICreditGrantShards(context.Context, []string) ([]int32, error)
	ListStaleOrgAIReservationShards(
		context.Context, pgtype.Timestamptz,
	) ([]int32, error)
	ListExpiredOrgAIUsageTextShards(context.Context) ([]int32, error)
	GrantOrgAICredits(
		context.Context, sqlc.GrantOrgAICreditsParams,
	) (sqlc.GrantOrgAICreditsRow, error)
	AbandonOrgAIReservations(
		context.Context, sqlc.AbandonOrgAIReservationsParams,
	) (sqlc.AbandonOrgAIReservationsRow, error)
	DeleteExpiredOrgAIUsageTexts(
		context.Context, sqlc.DeleteExpiredOrgAIUsageTextsParams,
	) (int32, error)
}

type orgAIJobs struct {
	queries            orgAIQueries
	write              shardWrite[orgAIQueries]
	reservationTimeout time.Duration
	now                func() time.Time
}

// EnableOrgAI runs the AI credit and retention jobs of a tenant that offers
// AI.
func (w *Worker) EnableOrgAI(config appconfig.AI) {
	w.orgAI = &orgAIJobs{
		queries:            w.queries,
		write:              poolWrite[orgAIQueries](w.retentionDB),
		reservationTimeout: config.ReservationTimeout,
		now:                time.Now,
	}
	w.jobs = append(w.jobs,
		periodicJob{
			name: "grant-org-ai-credits", interval: config.GrantCreditsInterval,
			run: w.grantOrgAICredits,
		},
		periodicJob{
			name:     "abandon-org-ai-reservations",
			interval: config.ReleaseReservationsInterval,
			run:      w.abandonOrgAIReservations,
		},
		periodicJob{
			name: "delete-org-ai-usage-texts", interval: w.pictureDeletionInterval,
			run: w.deleteOrgAIUsageTexts,
		},
	)
}

// grantOrgAICredits gives every Org on a plan with monthly credits its grant
// for the current UTC month. The plans and amounts come from the contract.
func (w *Worker) grantOrgAICredits(ctx context.Context) error {
	params := sqlc.GrantOrgAICreditsParams{TenantID: w.tenantID}
	for _, plan := range subscriptionspec.Plans() {
		if credits := subscriptionspec.AICreditsPerMonth(plan); credits > 0 {
			params.PlanOids = append(params.PlanOids, string(plan))
			params.Credits = append(params.Credits, credits)
		}
	}
	if len(params.PlanOids) == 0 {
		return nil
	}
	numbers, err := w.orgAI.queries.ListOrgAICreditGrantShards(ctx, params.PlanOids)
	if err != nil {
		return fmt.Errorf("list country shards due Org AI credits: %w", err)
	}
	return eachCountryShard(ctx, numbers, orgAIBatches,
		func(number int32) (bool, error) {
			batch := params
			batch.CountryShardID = number
			var row sqlc.GrantOrgAICreditsRow
			if err := w.orgAI.write(ctx, number, func(q orgAIQueries) (err error) {
				row, err = q.GrantOrgAICredits(ctx, batch)
				return err
			}); err != nil {
				return false, fmt.Errorf("grant Org AI credits: %w", err)
			}
			if row.GrantedCount != row.AuditCount {
				return false, fmt.Errorf("unaudited Org AI credit grants")
			}
			if row.GrantedCount > 0 {
				w.log.Info("Org AI credits granted", "event", "org_ai_credits_granted",
					"count", row.GrantedCount)
			}
			return row.GrantedCount >= 100, nil
		})
}

// abandonOrgAIReservations releases reservations whose request never
// settled, such as after a crash, charging nothing.
func (w *Worker) abandonOrgAIReservations(ctx context.Context) error {
	cutoff := w.orgAI.now().Add(-w.orgAI.reservationTimeout)
	numbers, err := w.orgAI.queries.ListStaleOrgAIReservationShards(
		ctx, dbvalue.Timestamp(cutoff))
	if err != nil {
		return fmt.Errorf("list country shards with stale reservations: %w", err)
	}
	return eachCountryShard(ctx, numbers, orgAIBatches,
		func(number int32) (bool, error) {
			var row sqlc.AbandonOrgAIReservationsRow
			if err := w.orgAI.write(ctx, number, func(q orgAIQueries) (err error) {
				row, err = q.AbandonOrgAIReservations(ctx,
					sqlc.AbandonOrgAIReservationsParams{
						CountryShardID: number,
						ReservedBefore: dbvalue.Timestamp(cutoff),
						TenantID:       w.tenantID,
					})
				return err
			}); err != nil {
				return false, fmt.Errorf("abandon Org AI reservations: %w", err)
			}
			if row.AbandonedCount != row.AuditCount {
				return false, fmt.Errorf("unaudited Org AI reservation release")
			}
			if row.AbandonedCount > 0 {
				w.log.Warn("Org AI reservations abandoned",
					"event", "org_ai_reservations_abandoned",
					"count", row.AbandonedCount)
			}
			return row.AbandonedCount >= 100, nil
		})
}

func (w *Worker) deleteOrgAIUsageTexts(ctx context.Context) error {
	numbers, err := w.orgAI.queries.ListExpiredOrgAIUsageTextShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with expired usage texts: %w", err)
	}
	return eachCountryShard(ctx, numbers, orgAIBatches,
		func(number int32) (bool, error) {
			var deleted int32
			if err := w.orgAI.write(ctx, number, func(q orgAIQueries) (err error) {
				deleted, err = q.DeleteExpiredOrgAIUsageTexts(ctx,
					sqlc.DeleteExpiredOrgAIUsageTextsParams{
						CountryShardID: number, TenantID: w.tenantID,
					})
				return err
			}); err != nil {
				return false, fmt.Errorf("delete expired Org AI usage texts: %w", err)
			}
			return deleted >= 1000, nil
		})
}
