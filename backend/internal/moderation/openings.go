package moderation

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"

	"backend/internal/db/sqlc"
	"backend/internal/hubapplications"
	"backend/internal/orgs/applicationchanges"
)

// openingEffect hides, restores, or deletes an Opening (MOD-OPN-001 to
// MOD-OPN-007). It locks the Opening and then all of its applications, so a
// hiring write that holds one of them commits first and a later one reads the
// Opening's new state.
func openingEffect(
	ctx context.Context, q *sqlc.Queries,
	target sqlc.LockModerationCaseByIDRow, d Decision,
) error {
	_, numberText, _ := strings.Cut(target.TargetKey, ":")
	number, err := strconv.ParseInt(numberText, 10, 32)
	if err != nil {
		return fmt.Errorf("parse Opening case key: %w", err)
	}
	opening, err := q.LockModerationOpening(ctx, sqlc.LockModerationOpeningParams{
		OrgDid: target.OwnerDid, OpeningNumber: int32(number),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrStateConflict
	}
	if err != nil {
		return fmt.Errorf("lock Opening: %w", err)
	}
	hidden := opening.ModerationHiddenAt.Valid
	if opening.ModerationDeletedAt.Valid ||
		hidden == (d.Action == moderationspec.ActionHide) {
		return ErrStateConflict
	}
	applications, err := q.LockModerationOpeningApplications(
		ctx, opening.OrgOpeningID)
	if err != nil {
		return fmt.Errorf("lock Opening applications: %w", err)
	}
	change := applicationchanges.Change{
		ActorID: d.AdminUserID, ByAdmin: true, TenantID: d.TenantID,
	}
	switch d.Action {
	case moderationspec.ActionHide:
		changed, err := q.HideModerationOpening(ctx, opening.OrgOpeningID)
		return oneRow("hide Opening", changed, err)
	case moderationspec.ActionRestore:
		// Before the restore: the shift is measured from the hide time.
		shifted, err := q.ShiftModerationOpeningOffers(ctx, opening.OrgOpeningID)
		if err != nil {
			return fmt.Errorf("shift offer deadlines: %w", err)
		}
		changed, err := q.RestoreModerationOpening(ctx, opening.OrgOpeningID)
		if err := oneRow("restore Opening", changed, err); err != nil {
			return err
		}
		change.Action = sqlc.VetchiumOrgApplicationHistoryActionOfferDeadlineMoved
		return applicationchanges.Record(ctx, q, shifted, change)
	case moderationspec.ActionDelete:
		return deleteOpening(ctx, q, d, opening.OrgOpeningID, applications, change)
	default:
		return fmt.Errorf("unknown content action %q", d.Action)
	}
}

func deleteOpening(
	ctx context.Context, q *sqlc.Queries, d Decision, openingID pgtype.UUID,
	applications []sqlc.LockModerationOpeningApplicationsRow,
	change applicationchanges.Change,
) error {
	deleted, err := q.DeleteModerationOpeningContent(ctx,
		sqlc.DeleteModerationOpeningContentParams{
			OrgOpeningID: openingID, TenantID: d.TenantID,
			ActorAdminUserID: d.AdminUserID,
		})
	if err := oneRow("delete Opening", deleted, err); err != nil {
		return err
	}
	ended, err := q.EndModerationOpeningApplications(ctx, openingID)
	if err != nil {
		return fmt.Errorf("end Opening applications: %w", err)
	}
	change.Action = sqlc.VetchiumOrgApplicationHistoryActionNotProgressing
	if err := applicationchanges.Record(ctx, q, ended, change); err != nil {
		return err
	}
	// The applications that had already ended are reported again, so that the
	// applicant's list drops the deleted title.
	done := make(map[pgtype.UUID]bool, len(ended))
	for _, id := range ended {
		done[id] = true
	}
	var rest []pgtype.UUID
	for _, application := range applications {
		if !application.Removed && !done[application.OrgApplicationID] {
			rest = append(rest, application.OrgApplicationID)
		}
	}
	if len(rest) == 0 {
		return nil
	}
	bumped, err := q.BumpModerationOpeningApplications(ctx, rest)
	if err != nil {
		return fmt.Errorf("move application versions: %w", err)
	}
	return hubapplications.EnqueueNotifiedChanges(ctx, q, bumped, "")
}

func oneRow(action string, changed int64, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	if changed != 1 {
		return fmt.Errorf("%s: locked Opening not changed", action)
	}
	return nil
}
