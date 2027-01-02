package moderation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"

	"backend/internal/db/sqlc"
)

// orgEffect suspends or reinstates an Org (MOD-ORG-001, MOD-ORG-004). It
// locks the domain, then the Org, then its users, and reads what it decides on
// in later statements.
func orgEffect(
	ctx context.Context, q *sqlc.Queries,
	target sqlc.LockModerationCaseByIDRow, d Decision,
) error {
	if _, err := q.LockModerationOrgDomain(ctx, target.OwnerDid); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrStateConflict
		}
		return fmt.Errorf("lock Org domain: %w", err)
	}
	state, err := q.LockModerationOrg(ctx, target.OwnerDid)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrStateConflict
	}
	if err != nil {
		return fmt.Errorf("lock Org: %w", err)
	}
	var changed int64
	if d.Action == moderationspec.ActionSuspend {
		if state != sqlc.VetchiumOrgStateActive &&
			state != sqlc.VetchiumOrgStateSuspended {
			return ErrStateConflict
		}
		if _, err := q.LockModerationOrgUsers(ctx, target.OwnerDid); err != nil {
			return fmt.Errorf("lock Org users: %w", err)
		}
		changed, err = q.SuspendModerationOrg(ctx, target.OwnerDid)
	} else {
		if state != sqlc.VetchiumOrgStateAdminSuspended {
			return ErrStateConflict
		}
		changed, err = q.ReinstateModerationOrg(ctx, target.OwnerDid)
	}
	if err != nil {
		return fmt.Errorf("set Org state: %w", err)
	}
	if changed != 1 {
		return fmt.Errorf("set Org state: %d rows", changed)
	}
	return nil
}
