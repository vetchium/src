package workers

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/db/sqlc"
	"backend/internal/hubapplications"
	"backend/internal/shardtx"
)

const maxHubRefreshBatches = 10

// refreshHubApplications re-reports to their applicants the applications
// whose projection is stale only because time passed: an unanswered
// interview that started (HP-HUB-007), and an offer about to expire, which
// also asks for the expiring email (HP-GEN-006).
func (w *Worker) refreshHubApplications(ctx context.Context) error {
	return errors.Join(
		w.refreshDueApplications(ctx, ""),
		w.refreshDueApplications(ctx, federationspec.NoticeOfferExpiring),
	)
}

// refreshDueApplications refreshes the projections due for a refresh, or with
// a notice, those whose offers are about to expire.
func (w *Worker) refreshDueApplications(
	ctx context.Context, notice federationspec.ApplicationNotice,
) error {
	read := sqlc.New(w.applicationDB)
	list := read.ListHubRefreshDueShards
	if notice != "" {
		list = read.ListExpiringOfferShards
	}
	numbers, err := list(ctx)
	if err != nil {
		return fmt.Errorf("list country shards to refresh: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxHubRefreshBatches,
		func(number int32) (bool, error) {
			n, err := refreshBatch(
				ctx, w.applicationDB, w.tenantID, number, notice)
			if err != nil {
				return false, fmt.Errorf("refresh Hub applications: %w", err)
			}
			return n > 0, nil
		})
}

// refreshBatch locks a batch, bumps its versions, and enqueues the events in
// one transaction. A notice selects the expiring-offer batch; none selects
// the stale-projection batch.
func refreshBatch(
	ctx context.Context, db *pgxpool.Pool, tenantID string,
	number int32, notice federationspec.ApplicationNotice,
) (int, error) {
	tx, err := shardtx.Begin(ctx, db, number)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	var ids []pgtype.UUID
	if notice == "" {
		ids, err = q.LockOrgApplicationsDueForHubRefresh(ctx, number)
	} else {
		ids, err = q.LockOrgApplicationsWithExpiringOffers(ctx, number)
	}
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	var changed []pgtype.UUID
	if notice == "" {
		rows, err := q.BumpOrgApplicationsForHubRefresh(ctx,
			sqlc.BumpOrgApplicationsForHubRefreshParams{
				ApplicationIds: ids, TenantID: tenantID,
			})
		if err != nil {
			return 0, err
		}
		for _, row := range rows {
			if row.BumpedRows != row.AuditRows {
				return 0, fmt.Errorf("incomplete projection refresh")
			}
			changed = append(changed, row.OrgApplicationID)
		}
	} else {
		rows, err := q.MarkOrgApplicationOffersExpiring(ctx,
			sqlc.MarkOrgApplicationOffersExpiringParams{
				ApplicationIds: ids, TenantID: tenantID,
			})
		if err != nil {
			return 0, err
		}
		for _, row := range rows {
			if row.MarkedRows != row.BumpedRows ||
				row.BumpedRows != row.AuditRows {
				return 0, fmt.Errorf("incomplete offer expiring notice")
			}
			changed = append(changed, row.OrgApplicationID)
		}
	}
	if len(changed) > 0 {
		if err := hubapplications.EnqueueNotifiedChanges(
			ctx, q, changed, notice,
		); err != nil {
			return 0, err
		}
	}
	return len(changed), tx.Commit(ctx)
}
