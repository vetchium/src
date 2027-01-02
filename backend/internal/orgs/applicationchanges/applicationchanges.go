// Package applicationchanges writes what every Org change to an application
// owes (agent-guides/hiring-pipeline.md, HP-GEN-007): a history entry and an
// audit event, both without notes or snapshot text, and the Hub projection
// event. Run it in the transaction that changed the applications.
package applicationchanges

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/hubapplications"
)

// Change describes one Org action over the applications it changed.
type Change struct {
	// Action is the history action, also the audit action's suffix.
	Action sqlc.VetchiumOrgApplicationHistoryAction
	// ActorID is the Org user who acted, or with ByAdmin the administrator.
	ActorID pgtype.UUID
	// ByAdmin records an administrator's moderation decision, which has no
	// request to correlate.
	ByAdmin bool
	// StageID, JoinedOn, and SeparatedOn record what the action concerns.
	StageID     pgtype.UUID
	JoinedOn    pgtype.Date
	SeparatedOn pgtype.Date
	// InterviewNumber is the interview an interview action concerns.
	InterviewNumber pgtype.Int4
	TenantID        string
	// IdempotencyKey correlates the audit events with the request.
	IdempotencyKey string
}

// Record appends the history entries and audit events for applicationIDs and
// enqueues their Hub projection events. Call it after the applications were
// updated; it fails unless every one got its history entry and audit event.
func Record(
	ctx context.Context, q sqlc.Querier, applicationIDs []pgtype.UUID,
	change Change,
) error {
	if len(applicationIDs) == 0 {
		return nil
	}
	params := sqlc.RecordOrgApplicationChangesParams{
		ApplicationIds: applicationIDs, Action: string(change.Action),
		ActorKind: "org_user",
		ActorID:   change.ActorID, StageID: change.StageID,
		JoinedOn: change.JoinedOn, SeparatedOn: change.SeparatedOn,
		InterviewNumber: change.InterviewNumber,
		TenantID:        change.TenantID, IdempotencyKey: dbvalue.Text(change.IdempotencyKey),
	}
	if change.ByAdmin {
		params.ActorKind, params.IdempotencyKey = "admin", pgtype.Text{}
	}
	row, err := q.RecordOrgApplicationChanges(ctx, params)
	if err != nil {
		return fmt.Errorf("record application changes: %w", err)
	}
	want := int64(len(applicationIDs))
	if row.SubjectRows != want || row.HistoryRows != want ||
		row.AuditRows != want {
		return fmt.Errorf("incomplete application change record")
	}
	return hubapplications.EnqueueNotifiedChanges(ctx, q, applicationIDs,
		hubapplications.NoticeFor(change.Action))
}

// MarkClosedOpeningNotProgressing applies a close request's bulk choice
// (HP-APP-005): every non-terminal application of the Opening the close just
// ended becomes not_progressing, if the request that closed it asked for
// that. It returns how many applications changed.
func MarkClosedOpeningNotProgressing(
	ctx context.Context, q sqlc.Querier, orgDID pgtype.UUID,
	openingNumber int32, change Change,
) (int, error) {
	ids, err := q.MarkClosedOpeningApplicationsNotProgressing(ctx,
		sqlc.MarkClosedOpeningApplicationsNotProgressingParams{
			OrgDid: orgDID, OpeningNumber: openingNumber,
		})
	if err != nil {
		return 0, fmt.Errorf("mark closed Opening applications: %w", err)
	}
	change.Action = sqlc.VetchiumOrgApplicationHistoryActionNotProgressing
	if err := Record(ctx, q, ids, change); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// ProviderChange describes one action a provider performed on a routed
// candidacy. The provider appears in history as an actor kind of its own and
// in the audit event by its Org and its user's email address.
type ProviderChange struct {
	Action          sqlc.VetchiumOrgApplicationHistoryAction
	StageID         pgtype.UUID
	InterviewNumber pgtype.Int4
	TenantID        string
	// CommandID correlates the audit event with the provider's command.
	CommandID      string
	EngagementID   pgtype.UUID
	ProviderOrgDID pgtype.UUID
	ActorEmail     string
}

// RecordProvider appends the history entry and audit event of a provider's
// action on applicationID and enqueues its Hub projection event, in the
// transaction that changed the application.
func RecordProvider(
	ctx context.Context, q sqlc.Querier, applicationID pgtype.UUID,
	change ProviderChange,
) error {
	row, err := q.RecordProviderApplicationChange(ctx,
		sqlc.RecordProviderApplicationChangeParams{
			ApplicationID: applicationID, Action: string(change.Action),
			StageID: change.StageID, InterviewNumber: change.InterviewNumber,
			TenantID: change.TenantID, ProviderOrgDid: change.ProviderOrgDID,
			ActorEmail: change.ActorEmail, CommandID: change.CommandID,
			EngagementID: change.EngagementID,
		})
	if err != nil {
		return fmt.Errorf("record provider application change: %w", err)
	}
	if row.SubjectRows != 1 || row.HistoryRows != 1 || row.AuditRows != 1 {
		return fmt.Errorf("incomplete provider application change record")
	}
	return hubapplications.EnqueueNotifiedChanges(ctx, q,
		[]pgtype.UUID{applicationID}, hubapplications.NoticeFor(change.Action))
}

// LockForApplicantAnswer takes the lock of an applicant's answer to an offer,
// an interview, or a consent request, and reports whether the Opening is
// hidden, which refuses every answer but a withdrawal (MOD-OPN-004).
func LockForApplicantAnswer(
	ctx context.Context, q sqlc.Querier,
	params sqlc.LockOrgApplicationForApplicantParams,
) (sqlc.LockOrgApplicationForApplicantRow, bool, error) {
	locked, err := q.LockOrgApplicationForApplicant(ctx, params)
	if err != nil {
		return locked, false, err
	}
	hidden, err := q.IsOrgApplicationOpeningHidden(ctx, locked.OrgApplicationID)
	if err != nil {
		return locked, false, fmt.Errorf("read Opening state: %w", err)
	}
	return locked, hidden, nil
}
